// Package pinecone keeps pieces of text in a Pinecone index with integrated
// embedding, through the Pinecone connector, and searches them by meaning.
// Pinecone embeds the text with a hosted model when it is written and when
// it is searched, so no vectors are made or kept here.
//
// Each call stays within Pinecone's limits: 96 records with text and 2 MB
// per write, 1,000 ids per delete, and the plan's embedding tokens per
// minute, which Pace keeps to. Rate limits are retried with backoff; a
// monthly limit that is used up is ErrQuota, which callers stop on.
package pinecone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
)

// APIVersion is the Pinecone API version every request names.
const APIVersion = "2025-10"

// Model is the hosted embedding model the index is made with. It reads up
// to 2,048 tokens of each record, more than a piece of code holds, and
// places code and the prose of release notes in the same space.
const Model = "llama-text-embed-v2"

// DefaultIndex names the index when Client.Index is empty.
const DefaultIndex = "omnidelta-code"

const (
	provider   = "pinecone"
	maxRecords = 96         // records with text in one write
	maxBytes   = 1800 << 10 // one write's body, under the 2 MB limit
	maxDelete  = 1000       // ids in one delete
	retries    = 5
)

// ErrQuota means the plan's monthly limit is used up: nothing more can be
// embedded, written or searched until the month turns or the plan grows.
var ErrQuota = errors.New("the Pinecone plan's monthly limit is used up")

// Record is a piece of text and the fields kept with it. Field names must
// not be "_id" or "text".
type Record struct {
	ID     string
	Text   string
	Fields map[string]any
}

// Hit is a record a search found, with how close its meaning is to the
// query: the cosine of the two embeddings, at most 1.
type Hit struct {
	ID     string         `json:"_id"`
	Score  float64        `json:"_score"`
	Fields map[string]any `json:"fields"`
}

// Usage is what a search cost, as Pinecone counts it.
type Usage struct {
	EmbedTokens int `json:"embed_total_tokens"`
	ReadUnits   int `json:"read_units"`
}

// Stats counts the records in the index, by namespace.
type Stats struct {
	Exists     bool
	Total      int
	Namespaces map[string]int
}

// Client writes to and searches one index through the gateway.
type Client struct {
	GW    *gateway.Client
	Index string // DefaultIndex when empty

	// Write and Read keep the embedding tokens per minute under the plan's
	// limits for passages and queries. Nil means no pacing.
	Write, Read *Pace

	mu    sync.Mutex
	ready bool
}

// NewClient returns a client paced for the smallest plan's limits: 250,000
// passage tokens and 50,000 query tokens a minute, with room to spare.
func NewClient(gw *gateway.Client) *Client {
	return &Client{GW: gw, Write: &Pace{PerMinute: 200_000}, Read: &Pace{PerMinute: 40_000}}
}

// Name is the index's name.
func (c *Client) Name() string {
	if c.Index == "" {
		return DefaultIndex
	}
	return c.Index
}

type indexInfo struct {
	Name   string `json:"name"`
	Status struct {
		Ready bool   `json:"ready"`
		State string `json:"state"`
	} `json:"status"`
	Embed *struct {
		Model    string            `json:"model"`
		FieldMap map[string]string `json:"field_map"`
	} `json:"embed"`
}

// Ensure makes the index on first use and waits until it is ready. An
// index of the same name that does not embed a text field is not ours, and
// is an error rather than something to change.
func (c *Client) Ensure(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ready {
		return nil
	}
	name := c.Name()
	var ix indexInfo
	err := c.call(ctx, http.MethodGet, "/indexes/"+name, nil, "", &ix)
	if status(err) == http.StatusNotFound {
		body, _ := json.Marshal(map[string]any{
			"name": name, "cloud": "aws", "region": "us-east-1", // the only region on Pinecone's free plan
			"deletion_protection": "disabled",
			"tags":                map[string]string{"made-by": "omnidelta"},
			"embed": map[string]any{
				"model": Model, "metric": "cosine", "field_map": map[string]string{"text": "text"},
				"write_parameters": map[string]string{"input_type": "passage", "truncate": "END"},
				"read_parameters":  map[string]string{"input_type": "query", "truncate": "END"},
			},
		})
		err = c.call(ctx, http.MethodPost, "/indexes/create-for-model", body, "application/json", &ix)
		if status(err) == http.StatusConflict { // made at the same moment elsewhere
			err = c.call(ctx, http.MethodGet, "/indexes/"+name, nil, "", &ix)
		}
	}
	if err != nil {
		return fmt.Errorf("pinecone: index %s: %w", name, err)
	}
	if ix.Embed == nil || ix.Embed.FieldMap["text"] != "text" {
		return fmt.Errorf("pinecone: index %s exists but does not embed a text field, so it was not made by Omnidelta", name)
	}
	deadline := time.Now().Add(3 * time.Minute)
	for !ix.Status.Ready {
		if time.Now().After(deadline) {
			return fmt.Errorf("pinecone: index %s is not ready after 3 minutes (%s)", name, ix.Status.State)
		}
		if err := sleep(ctx, readyPoll); err != nil {
			return err
		}
		if err := c.call(ctx, http.MethodGet, "/indexes/"+name, nil, "", &ix); err != nil {
			return fmt.Errorf("pinecone: index %s: %w", name, err)
		}
	}
	c.ready = true
	return nil
}

// readyPoll is how often a new index is asked whether it is ready.
var readyPoll = 2 * time.Second

// Upsert writes records into a namespace, replacing any with the same id,
// in as few requests as the limits allow.
func (c *Client) Upsert(ctx context.Context, ns string, recs []Record) error {
	path := "/indexes/" + c.Name() + "/records/namespaces/" + url.PathEscape(ns) + "/upsert"
	for start := 0; start < len(recs); {
		var buf bytes.Buffer
		n, tokens := 0, 0
		for start+n < len(recs) && n < maxRecords {
			r := recs[start+n]
			line, err := recordJSON(r)
			if err != nil {
				return err
			}
			if n > 0 && buf.Len()+len(line)+1 > maxBytes {
				break
			}
			buf.Write(line)
			buf.WriteByte('\n')
			tokens += Tokens(r.Text)
			n++
		}
		if err := c.Write.Wait(ctx, tokens); err != nil {
			return err
		}
		if err := c.call(ctx, http.MethodPost, path, buf.Bytes(), "application/x-ndjson", nil); err != nil {
			return fmt.Errorf("pinecone: write %d records: %w", n, err)
		}
		start += n
	}
	return nil
}

func recordJSON(r Record) ([]byte, error) {
	m := make(map[string]any, len(r.Fields)+2)
	for k, v := range r.Fields {
		m[k] = v
	}
	m["_id"], m["text"] = r.ID, r.Text
	return json.Marshal(m)
}

// Delete removes records by id from a namespace.
func (c *Client) Delete(ctx context.Context, ns string, ids []string) error {
	for start := 0; start < len(ids); start += maxDelete {
		part := ids[start:min(start+maxDelete, len(ids))]
		body, _ := json.Marshal(map[string]any{"ids": part, "namespace": ns})
		err := c.call(ctx, http.MethodPost, "/indexes/"+c.Name()+"/vectors/delete", body, "application/json", nil)
		if err != nil && status(err) != http.StatusNotFound {
			return fmt.Errorf("pinecone: delete %d records: %w", len(part), err)
		}
	}
	return nil
}

// Clear removes every record from a namespace. The connector does not
// allow deleting a namespace itself; an empty one costs nothing.
func (c *Client) Clear(ctx context.Context, ns string) error {
	body, _ := json.Marshal(map[string]any{"deleteAll": true, "namespace": ns})
	err := c.call(ctx, http.MethodPost, "/indexes/"+c.Name()+"/vectors/delete", body, "application/json", nil)
	if err != nil && status(err) != http.StatusNotFound {
		return fmt.Errorf("pinecone: clear a namespace: %w", err)
	}
	return nil
}

// Search finds the records of a namespace closest in meaning to text, the
// closest first, with the fields asked for.
func (c *Client) Search(ctx context.Context, ns, text string, topK int, fields []string) ([]Hit, Usage, error) {
	var req struct {
		Query struct {
			Inputs struct {
				Text string `json:"text"`
			} `json:"inputs"`
			TopK int `json:"top_k"`
		} `json:"query"`
		Fields []string `json:"fields,omitempty"`
	}
	req.Query.Inputs.Text, req.Query.TopK, req.Fields = text, topK, fields
	body, _ := json.Marshal(req)
	if err := c.Read.Wait(ctx, Tokens(text)); err != nil {
		return nil, Usage{}, err
	}
	var resp struct {
		Result struct {
			Hits []Hit `json:"hits"`
		} `json:"result"`
		Usage Usage `json:"usage"`
	}
	path := "/indexes/" + c.Name() + "/records/namespaces/" + url.PathEscape(ns) + "/search"
	if err := c.call(ctx, http.MethodPost, path, body, "application/json", &resp); err != nil {
		if status(err) == http.StatusNotFound { // nothing written to the namespace yet
			return nil, Usage{}, nil
		}
		return nil, Usage{}, fmt.Errorf("pinecone: search: %w", err)
	}
	return resp.Result.Hits, resp.Usage, nil
}

// Stats counts the records in the index. A missing index has none.
func (c *Client) Stats(ctx context.Context) (Stats, error) {
	var resp struct {
		Namespaces map[string]struct {
			Count int `json:"vectorCount"`
		} `json:"namespaces"`
		Total int `json:"totalVectorCount"`
	}
	err := c.call(ctx, http.MethodPost, "/indexes/"+c.Name()+"/describe_index_stats", []byte("{}"), "application/json", &resp)
	if status(err) == http.StatusNotFound {
		return Stats{}, nil
	}
	if err != nil {
		return Stats{}, fmt.Errorf("pinecone: stats: %w", err)
	}
	out := Stats{Exists: true, Total: resp.Total, Namespaces: map[string]int{}}
	for ns, v := range resp.Namespaces {
		out.Namespaces[ns] = v.Count
	}
	return out, nil
}

// call sends one request, retrying rate limits, server errors and lost
// connections with backoff. The body is sent again on each try.
func (c *Client) call(ctx context.Context, method, path string, body []byte, contentType string, out any) error {
	var last error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			if err := sleep(ctx, wait(attempt, last)); err != nil {
				return err
			}
		}
		h := http.Header{"X-Pinecone-Api-Version": {APIVersion}}
		if contentType != "" {
			h.Set("Content-Type", contentType)
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		actx, cancel := context.WithTimeout(ctx, 90*time.Second)
		resp, err := c.GW.DoHeader(actx, provider, method, path, rd, h)
		if err != nil {
			cancel()
			if errors.Is(err, gateway.ErrNotConnected) || ctx.Err() != nil {
				return err
			}
			last = err
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		cancel()
		if resp.StatusCode/100 == 2 {
			if out != nil && len(bytes.TrimSpace(data)) > 0 {
				if err := json.Unmarshal(data, out); err != nil {
					return fmt.Errorf("decode %s: %w", path, err)
				}
			}
			return nil
		}
		msg := message(data)
		if resp.StatusCode == http.StatusTooManyRequests && strings.Contains(strings.ToLower(msg), "month") {
			return fmt.Errorf("%w: %s", ErrQuota, msg)
		}
		last = &retryError{StatusError: gateway.StatusError{Provider: provider, Path: path, Status: resp.StatusCode, Body: msg},
			after: retryAfter(resp.Header.Get("Retry-After"))}
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
			return &last.(*retryError).StatusError
		}
	}
	if re, ok := last.(*retryError); ok {
		return &re.StatusError
	}
	return last
}

// retryError is a failed answer and how long it asked to wait.
type retryError struct {
	gateway.StatusError
	after time.Duration
}

// backoff is the first wait between tries; each next one doubles, to 30 s.
var backoff = time.Second

func wait(attempt int, last error) time.Duration {
	if re, ok := last.(*retryError); ok && re.after > 0 {
		return min(re.after, time.Minute)
	}
	return min(backoff<<(attempt-1), 30*time.Second)
}

func retryAfter(v string) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	return 0
}

// message is what an error answer says: Pinecone's error message, or the
// gateway's.
func message(data []byte) string {
	var e struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(data, &e) == nil {
		var inner struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		var plain string
		switch {
		case json.Unmarshal(e.Error, &inner) == nil && inner.Message != "":
			return inner.Message
		case json.Unmarshal(e.Error, &plain) == nil && plain != "":
			return plain
		case e.Message != "":
			return e.Message
		}
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

func status(err error) int {
	var se *gateway.StatusError
	if errors.As(err, &se) {
		return se.Status
	}
	return 0
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Tokens estimates how many tokens a text embeds as. Code has more tokens
// per letter than prose, so this counts high: one per three bytes.
func Tokens(text string) int { return len(text)/3 + 1 }

// Pace keeps the tokens sent in any minute under PerMinute: a request
// waits until the last minute's leave room for it. One larger than the
// limit waits for an empty minute.
type Pace struct {
	PerMinute int
	Window    time.Duration // a minute when zero; shorter in tests

	mu   sync.Mutex
	sent []spent
}

type spent struct {
	at time.Time
	n  int
}

// Wait returns once n tokens may be sent, and counts them as sent.
func (p *Pace) Wait(ctx context.Context, n int) error {
	if p == nil || p.PerMinute <= 0 {
		return nil
	}
	n = min(n, p.PerMinute)
	for {
		p.mu.Lock()
		window := p.Window
		if window == 0 {
			window = time.Minute
		}
		now := time.Now()
		cut := now.Add(-window)
		i := 0
		for i < len(p.sent) && !p.sent[i].at.After(cut) {
			i++
		}
		p.sent = p.sent[i:]
		used := 0
		for _, s := range p.sent {
			used += s.n
		}
		if used+n <= p.PerMinute {
			p.sent = append(p.sent, spent{now, n})
			p.mu.Unlock()
			return nil
		}
		d := p.sent[0].at.Sub(cut) + 10*time.Millisecond
		p.mu.Unlock()
		if err := sleep(ctx, d); err != nil {
			return err
		}
	}
}
