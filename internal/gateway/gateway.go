// Package gateway calls connected services through the Sprites connector
// gateway. The gateway attaches the stored credential and identifies the
// calling Sprite from Fly's request signature, so these calls only work from
// inside a Sprite that the connector's access policy allows.
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// ListURL lists the connectors the calling Sprite may use.
const ListURL = "https://api.sprites.dev/v1/gateway/list"

// ErrNotConnected means no connector for the provider reaches this Sprite.
var ErrNotConnected = errors.New("connector not connected")

// Connection is one connector this Sprite may use.
type Connection struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Name     string `json:"display_name"`
	BaseURL  string `json:"gateway_base_url"`
}

// Client discovers connections once and sends requests through them.
type Client struct {
	HTTP    *http.Client
	ListURL string

	mu    sync.Mutex
	conns map[string]Connection
}

// New returns a client for the real gateway.
func New() *Client {
	return &Client{HTTP: &http.Client{Timeout: 60 * time.Second}, ListURL: ListURL}
}

// Connections returns this Sprite's connections keyed by provider, such as
// "typesafe" or "tigris". The list is fetched once and cached.
func (c *Client) Connections(ctx context.Context) (map[string]Connection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conns != nil {
		return c.conns, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.ListURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gateway list: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return nil, fmt.Errorf("gateway list: HTTP %d: %s (connectors only work inside a Sprite)", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	var body struct {
		Connections []Connection `json:"connections"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("gateway list: decode: %w", err)
	}
	conns := make(map[string]Connection, len(body.Connections))
	for _, cn := range body.Connections {
		if _, dup := conns[cn.Provider]; !dup && cn.BaseURL != "" {
			conns[cn.Provider] = cn
		}
	}
	c.conns = conns
	return conns, nil
}

// Providers returns the connected provider names, sorted.
func Providers(conns map[string]Connection) []string {
	names := make([]string, 0, len(conns))
	for p := range conns {
		names = append(names, p)
	}
	sort.Strings(names)
	return names
}

// Connection returns the connection for provider.
func (c *Client) Connection(ctx context.Context, provider string) (Connection, error) {
	conns, err := c.Connections(ctx)
	if err != nil {
		return Connection{}, err
	}
	cn, ok := conns[provider]
	if !ok {
		return Connection{}, fmt.Errorf("%s: %w", provider, ErrNotConnected)
	}
	return cn, nil
}

// Do sends a request to the provider's API through the gateway. path is the
// provider's own API path, such as "/v1/models".
func (c *Client) Do(ctx context.Context, provider, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	h := http.Header{}
	if body != nil && contentType != "" {
		h.Set("Content-Type", contentType)
	}
	return c.DoHeader(ctx, provider, method, path, body, h)
}

// DoHeader is Do with the request's headers given, for an API that wants
// its own, such as a version header. The gateway adds the credential.
func (c *Client) DoHeader(ctx context.Context, provider, method, path string, body io.Reader, h http.Header) (*http.Response, error) {
	cn, err := c.Connection(ctx, provider)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(cn.BaseURL, "/")+path, body)
	if err != nil {
		return nil, err
	}
	for k, vs := range h {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", provider, path, err)
	}
	return resp, nil
}

// StatusError is a non-2xx answer from a provider.
type StatusError struct {
	Provider, Path string
	Status         int
	Body           string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s %s: HTTP %d: %s", e.Provider, e.Path, e.Status, e.Body)
}

// JSON sends in as JSON (when non-nil) and decodes a 2xx answer into out
// (when non-nil).
func (c *Client) JSON(ctx context.Context, provider, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("%s %s: encode: %w", provider, path, err)
		}
		body = bytes.NewReader(b)
	}
	resp, err := c.Do(ctx, provider, method, path, body, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return &StatusError{Provider: provider, Path: path, Status: resp.StatusCode, Body: strings.TrimSpace(string(snippet))}
	}
	if out == nil {
		_, err := io.Copy(io.Discard, resp.Body)
		return err
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%s %s: decode: %w", provider, path, err)
	}
	return nil
}
