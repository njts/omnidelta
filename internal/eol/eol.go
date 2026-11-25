// Package eol reads end-of-life dates from endoflife.date, which gathers
// them from each project. It is a data source, not an official source: the
// dates it gives are shown with a link to its record, as it published them.
package eol

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// API is endoflife.date's address.
var API = "https://endoflife.date/api/v1"

// Release is one release cycle of a product, such as Python 3.8.
type Release struct {
	Product      string // endoflife.date's name for the product, such as python
	ProductLabel string // its display name, such as Python
	Name         string // the cycle, such as 3.8
	IsEOL        bool
	EOLFrom      string // YYYY-MM-DD; empty when no date is set
	Latest       string // the cycle's last release, such as 3.8.20
	LatestDate   string
	Raw          string // the record as the API returned it, for quoting
}

// PageURL is the product's page on endoflife.date.
func PageURL(product string) string { return "https://endoflife.date/" + url.PathEscape(product) }

// RecordURL is the cycle's record in the API, which holds Quote verbatim.
func (r Release) RecordURL() string {
	return API + "/products/" + url.PathEscape(r.Product) + "/releases/" + url.PathEscape(r.Name)
}

// Quote is the part of the record that states the end of life, exactly as
// the API returned it.
func (r Release) Quote() string {
	start := strings.Index(r.Raw, `"isEol":`)
	key := `"eolFrom":`
	end := strings.Index(r.Raw, key)
	if end >= 0 {
		if rest := r.Raw[end+len(key):]; strings.HasPrefix(rest, `"`) {
			if i := strings.IndexByte(rest[1:], '"'); i >= 0 {
				end += len(key) + i + 2
			}
		} else if strings.HasPrefix(rest, "null") {
			end += len(key) + 4
		}
	}
	switch {
	case start >= 0 && end > start && end-start <= 80:
		return r.Raw[start:end]
	case start >= 0:
		if i := strings.IndexAny(r.Raw[start:], ",}"); i > 0 {
			return r.Raw[start : start+i]
		}
	}
	return ""
}

// EOLDate is the end-of-life date, if one is set.
func (r Release) EOLDate() (time.Time, bool) {
	t, err := time.Parse("2006-01-02", r.EOLFrom)
	return t, err == nil
}

// Client reads endoflife.date, keeping each product for a while: its dates
// change a few times a year.
type Client struct {
	HTTP *http.Client
	Base string        // API when empty
	TTL  time.Duration // how long a product is kept; 12 hours when zero

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	at    time.Time
	label string
	rels  []Release
}

// Release finds the cycle that version belongs to: the longest cycle name
// that starts it, so 3.8 for 3.8.10 or 3.8-slim, and never 3.1 for 3.16.
func (c *Client) Release(ctx context.Context, product, version string) (Release, bool, error) {
	rels, err := c.releases(ctx, product)
	if err != nil {
		return Release{}, false, err
	}
	r, ok := Match(rels, version)
	return r, ok, nil
}

// Match picks the cycle a version belongs to.
func Match(rels []Release, version string) (Release, bool) {
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	var best Release
	found := false
	for _, r := range rels {
		if r.Name == "" || !strings.HasPrefix(v, r.Name) {
			continue
		}
		if rest := v[len(r.Name):]; rest != "" && rest[0] >= '0' && rest[0] <= '9' {
			continue
		}
		if !found || len(r.Name) > len(best.Name) {
			best, found = r, true
		}
	}
	return best, found
}

func (c *Client) releases(ctx context.Context, product string) ([]Release, error) {
	ttl := c.TTL
	if ttl == 0 {
		ttl = 12 * time.Hour
	}
	c.mu.Lock()
	if e, ok := c.cache[product]; ok && time.Since(e.at) < ttl {
		c.mu.Unlock()
		return e.rels, nil
	}
	c.mu.Unlock()

	base := strings.TrimSuffix(c.Base, "/")
	if base == "" {
		base = API
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	var body []byte
	var last error
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		actx, cancel := context.WithTimeout(ctx, 30*time.Second)
		req, err := http.NewRequestWithContext(actx, http.MethodGet, base+"/products/"+url.PathEscape(product), nil)
		if err != nil {
			cancel()
			return nil, err
		}
		resp, err := hc.Do(req)
		if err != nil {
			cancel()
			last = fmt.Errorf("endoflife.date %s: %w", product, err)
			continue
		}
		body, err = io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		cancel()
		switch {
		case err != nil:
			last = fmt.Errorf("endoflife.date %s: %w", product, err)
			continue
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			last = fmt.Errorf("endoflife.date %s: HTTP %d", product, resp.StatusCode)
			continue
		case resp.StatusCode != http.StatusOK:
			return nil, fmt.Errorf("endoflife.date %s: HTTP %d", product, resp.StatusCode)
		}
		last = nil
		break
	}
	if last != nil {
		return nil, last
	}
	rels, label, err := parse(product, body)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.cache == nil {
		c.cache = map[string]cached{}
	}
	c.cache[product] = cached{at: time.Now(), label: label, rels: rels}
	c.mu.Unlock()
	return rels, nil
}

// parse reads a product's record, keeping each release's raw text.
func parse(product string, body []byte) ([]Release, string, error) {
	var doc struct {
		Result struct {
			Label    string            `json:"label"`
			Releases []json.RawMessage `json:"releases"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, "", fmt.Errorf("endoflife.date %s: %w", product, err)
	}
	var out []Release
	for _, raw := range doc.Result.Releases {
		var r struct {
			Name    string `json:"name"`
			IsEol   bool   `json:"isEol"`
			EolFrom string `json:"eolFrom"`
			Latest  *struct {
				Name string `json:"name"`
				Date string `json:"date"`
			} `json:"latest"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			continue
		}
		rel := Release{Product: product, ProductLabel: doc.Result.Label, Name: r.Name, IsEOL: r.IsEol, EOLFrom: r.EolFrom, Raw: string(raw)}
		if r.Latest != nil {
			rel.Latest, rel.LatestDate = r.Latest.Name, r.Latest.Date
		}
		out = append(out, rel)
	}
	return out, doc.Result.Label, nil
}
