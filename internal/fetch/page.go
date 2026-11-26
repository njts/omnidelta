package fetch

import (
	"context"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/egress"
)

// Web fetches pages over plain HTTPS.
type Web struct {
	HTTP *http.Client
}

// NewWeb returns a fetcher with a timeout and a plain, honest user agent.
// Pages and their redirects reach public addresses only.
func NewWeb() *Web { return &Web{HTTP: egress.Client(30 * time.Second)} }

// minPageText is how much text a page must have for a direct fetch to count;
// less usually means the page is drawn by JavaScript.
const minPageText = 600

// Page returns a page's text: fetched directly, or read by the page reader
// when the direct fetch fails or comes back nearly empty.
func (f *Fetcher) Page(ctx context.Context, u string) (string, error) {
	var text string
	var err error
	if f.Web != nil {
		text, err = f.Web.Text(ctx, u)
	}
	if (err != nil || len(text) < minPageText) && f.Pages != nil {
		if _, rendered, rerr := f.Pages.Contents(ctx, u); rerr == nil && len(rendered) > len(text) {
			return clip(rendered, maxPageBytes), nil
		} else if err == nil && rerr != nil && text == "" {
			err = rerr
		}
	}
	if err != nil {
		return "", err
	}
	return clip(text, maxPageBytes), nil
}

// Text fetches an HTML or text page and returns its readable text.
func (w *Web) Text(ctx context.Context, u string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "text/html,text/plain;q=0.9")
	req.Header.Set("User-Agent", "omnidelta (changelog reader)")
	resp, err := w.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: HTTP %d", u, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt == "text/plain" || mt == "text/markdown" {
		return string(body), nil
	}
	return HTMLText(string(body)), nil
}

var (
	dropRE    = regexp.MustCompile(`(?is)<(script|style|noscript|svg|head|nav|footer|template)\b.*?</\s*(script|style|noscript|svg|head|nav|footer|template)\s*>`)
	commentRE = regexp.MustCompile(`(?s)<!--.*?-->`)
	breakRE   = regexp.MustCompile(`(?i)<(br|/p|/div|/tr|/h[1-6]|/section|/article|/pre|/table|/ul|/ol|/dt|/dd|hr)\b[^>]*>`)
	itemRE    = regexp.MustCompile(`(?i)<li\b[^>]*>`)
	headRE    = regexp.MustCompile(`(?i)<h([1-6])\b[^>]*>`)
	cellRE    = regexp.MustCompile(`(?i)</t[dh]\s*>`)
	tagRE     = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRE   = regexp.MustCompile(`[ \t\f\v\r\x{00a0}]+`)
	blankRE   = regexp.MustCompile(`\n{3,}`)
)

// HTMLText turns HTML into plain text with one block per line: headings
// keep a # marker, list items a dash, and table cells a separator, so the
// reader can still see the page's structure.
func HTMLText(s string) string {
	s = commentRE.ReplaceAllString(s, "")
	s = dropRE.ReplaceAllString(s, "")
	s = headRE.ReplaceAllStringFunc(s, func(m string) string {
		return "\n" + strings.Repeat("#", int(m[2]-'0')) + " "
	})
	s = itemRE.ReplaceAllString(s, "\n- ")
	s = cellRE.ReplaceAllString(s, " | ")
	s = breakRE.ReplaceAllString(s, "\n")
	s = tagRE.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(spaceRE.ReplaceAllString(l, " "))
	}
	s = strings.Join(lines, "\n")
	return strings.TrimSpace(blankRE.ReplaceAllString(s, "\n\n"))
}
