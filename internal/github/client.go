package github

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
)

const provider = "github"

// Client calls the GitHub REST API through the GitHub connector.
type Client struct {
	GW *gateway.Client
}

// NewClient returns a client whose requests are bounded by their contexts
// rather than a fixed timeout, so large tarballs can download.
func NewClient() *Client {
	return &Client{GW: &gateway.Client{HTTP: &http.Client{}, ListURL: gateway.ListURL}}
}

// Repo is the part of a repository the app uses.
type Repo struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func repoPath(owner, repo string) string {
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
}

// Repo fetches a repository.
func (c *Client) Repo(ctx context.Context, owner, repo string) (Repo, error) {
	var r Repo
	err := retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, repoPath(owner, repo), nil, &r)
	})
	return r, err
}

// HeadSHA returns the commit at the head of the repo's default branch.
func (c *Client) HeadSHA(ctx context.Context, owner, repo string) (string, error) {
	r, err := c.Repo(ctx, owner, repo)
	if err != nil {
		return "", err
	}
	var b struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	err = retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, repoPath(owner, repo)+"/branches/"+url.PathEscape(r.DefaultBranch), nil, &b)
	})
	if err != nil {
		return "", err
	}
	if b.Commit.SHA == "" {
		return "", fmt.Errorf("github: branch %s of %s/%s has no commit", r.DefaultBranch, owner, repo)
	}
	return b.Commit.SHA, nil
}

// Tarball streams the repo's files at ref as a gzipped tarball. GitHub
// answers with a redirect to a short-lived download URL, which the HTTP
// client follows. The caller closes the body; ctx bounds the whole download.
func (c *Client) Tarball(ctx context.Context, owner, repo, ref string) (io.ReadCloser, error) {
	path := repoPath(owner, repo) + "/tarball/" + url.PathEscape(ref)
	var body io.ReadCloser
	err := retry(ctx, 0, func(ctx context.Context) error {
		resp, err := c.GW.Do(ctx, provider, http.MethodGet, path, nil, "")
		if err != nil {
			return redact(err)
		}
		if resp.StatusCode != http.StatusOK {
			snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
			resp.Body.Close()
			return &gateway.StatusError{Provider: provider, Path: path, Status: resp.StatusCode, Body: strings.TrimSpace(string(snippet))}
		}
		body = resp.Body
		return nil
	})
	return body, err
}

// apiTimeout bounds one JSON call, body included.
const apiTimeout = 60 * time.Second

// backoff is the wait before retry attempt n (1 or 2).
var backoff = func(n int) time.Duration { return time.Duration(n) * 2 * time.Second }

// retry runs fn up to three times, backing off after rate limits, server
// errors and network failures. With perAttempt set, each attempt has that
// timeout; fn must then finish reading its response before it returns.
func retry(ctx context.Context, perAttempt time.Duration, fn func(context.Context) error) error {
	var err error
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return err
			case <-time.After(backoff(attempt)):
			}
		}
		if perAttempt > 0 {
			actx, cancel := context.WithTimeout(ctx, perAttempt)
			err = fn(actx)
			cancel()
		} else {
			err = fn(ctx)
		}
		if err == nil || !retryable(err) {
			return err
		}
	}
	return err
}

func retryable(err error) bool {
	var se *gateway.StatusError
	if errors.As(err, &se) {
		return se.Status == http.StatusTooManyRequests || se.Status >= 500
	}
	return !errors.Is(err, gateway.ErrNotConnected) && !errors.Is(err, context.Canceled)
}

// redact drops query strings from URLs in an error: the tarball download
// URL carries a temporary token.
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, perr := url.Parse(ue.URL); perr == nil && u.RawQuery != "" {
			u.RawQuery = ""
			return fmt.Errorf("github tarball: %w", &url.Error{Op: ue.Op, URL: u.String(), Err: ue.Err})
		}
	}
	return err
}

// RootFiles returns the repo's default branch and the names of the files at
// its root, where changelogs live.
func (c *Client) RootFiles(ctx context.Context, owner, repo string) (string, []string, error) {
	r, err := c.Repo(ctx, owner, repo)
	if err != nil {
		return "", nil, err
	}
	var entries []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	err = retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, repoPath(owner, repo)+"/contents/", nil, &entries)
	})
	if err != nil {
		return "", nil, err
	}
	var files []string
	for _, e := range entries {
		if e.Type == "file" {
			files = append(files, e.Name)
		}
	}
	return r.DefaultBranch, files, nil
}

// HasReleases reports whether the repo publishes GitHub releases.
func (c *Client) HasReleases(ctx context.Context, owner, repo string) (bool, error) {
	var releases []struct {
		ID int64 `json:"id"`
	}
	err := retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, repoPath(owner, repo)+"/releases?per_page=1", nil, &releases)
	})
	return len(releases) > 0, err
}

// Release is one GitHub release.
type Release struct {
	Tag         string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	URL         string    `json:"html_url"`
	PublishedAt time.Time `json:"published_at"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
}

// Releases returns the repo's newest releases, up to n (at most 100).
func (c *Client) Releases(ctx context.Context, owner, repo string, n int) ([]Release, error) {
	var out []Release
	err := retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, fmt.Sprintf("%s/releases?per_page=%d", repoPath(owner, repo), min(max(n, 1), 100)), nil, &out)
	})
	return out, err
}

// ReleaseByTag returns the release for a tag.
func (c *Client) ReleaseByTag(ctx context.Context, owner, repo, tag string) (Release, error) {
	var out Release
	err := retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, repoPath(owner, repo)+"/releases/tags/"+url.PathEscape(tag), nil, &out)
	})
	return out, err
}

// File returns a text file from the repo at ref (the default branch when
// empty). Files up to 1 MB are served this way.
func (c *Client) File(ctx context.Context, owner, repo, path, ref string) (string, error) {
	p := repoPath(owner, repo) + "/contents/" + escapePath(path)
	if ref != "" {
		p += "?ref=" + url.QueryEscape(ref)
	}
	var out struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, p, nil, &out)
	}); err != nil {
		return "", err
	}
	if out.Encoding != "base64" {
		return "", fmt.Errorf("github: %s/%s %s: unexpected encoding %q", owner, repo, path, out.Encoding)
	}
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
	if err != nil {
		return "", fmt.Errorf("github: %s/%s %s: %w", owner, repo, path, err)
	}
	return string(b), nil
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// Discussion is one GitHub discussion.
type Discussion struct {
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
}

// Discussion reads a discussion. The REST API has none, so this asks
// GraphQL, which the connector forwards.
func (c *Client) Discussion(ctx context.Context, owner, repo string, number int) (Discussion, error) {
	in := map[string]any{
		"query":     `query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) { discussion(number: $number) { title url body createdAt } } }`,
		"variables": map[string]any{"owner": owner, "name": repo, "number": number},
	}
	var out struct {
		Data struct {
			Repository struct {
				Discussion *Discussion `json:"discussion"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodPost, "/graphql", in, &out)
	}); err != nil {
		return Discussion{}, err
	}
	if len(out.Errors) > 0 {
		return Discussion{}, fmt.Errorf("github: discussion %s/%s#%d: %s", owner, repo, number, out.Errors[0].Message)
	}
	if out.Data.Repository.Discussion == nil {
		return Discussion{}, fmt.Errorf("github: discussion %s/%s#%d not found", owner, repo, number)
	}
	return *out.Data.Repository.Discussion, nil
}
