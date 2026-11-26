package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	var ge *StatusError
	if errors.As(err, &ge) {
		return ge.Status == http.StatusTooManyRequests || ge.Status >= 500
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
	// The path comes from links in upstream text. One with "." or ".." in
	// it could climb out of this repo's contents, so it is not sent at all.
	if !inRepo(path) {
		return "", fmt.Errorf("%w: %q", ErrBadPath, path)
	}
	p := repoPath(owner, repo) + "/contents/" + escapePath(path)
	if ref != "" {
		p += "?ref=" + url.QueryEscape(ref)
	}
	var out struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
		SHA      string `json:"sha"`
		Size     int64  `json:"size"`
	}
	if err := retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, p, nil, &out)
	}); err != nil {
		return "", err
	}
	// A file over 1 MB comes without its content; the git blob API serves
	// it. Long changelogs, such as botocore's, are that large.
	if out.Encoding == "none" && out.SHA != "" {
		if out.Size > maxBlob {
			return "", fmt.Errorf("github: %s/%s %s: %d bytes is more than the %d read", owner, repo, path, out.Size, maxBlob)
		}
		var blob struct {
			Encoding string `json:"encoding"`
			Content  string `json:"content"`
		}
		bp := repoPath(owner, repo) + "/git/blobs/" + url.PathEscape(out.SHA)
		if err := retry(ctx, apiTimeout, func(ctx context.Context) error {
			return c.GW.JSON(ctx, provider, http.MethodGet, bp, nil, &blob)
		}); err != nil {
			return "", err
		}
		out.Encoding, out.Content = blob.Encoding, blob.Content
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

// maxBlob is the largest file File reads.
const maxBlob = 16 << 20

// ErrBadPath means a path names no file in a repo: it is empty, absolute,
// or has an empty, "." or ".." part.
var ErrBadPath = errors.New("github: not a path to a file in the repo")

// inRepo reports whether path names a file inside a repo.
func inRepo(path string) bool {
	if path == "" {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// MissingRef reports whether GitHub answered that a ref names no commit, as
// it does for a branch that was renamed, such as master to main.
func MissingRef(err error) bool {
	status, message, ok := StatusOf(err)
	return ok && status == http.StatusNotFound && strings.HasPrefix(message, "No commit found for the ref")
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
	// AuthorAssociation is how its author stands with the repo: OWNER,
	// MEMBER, COLLABORATOR, CONTRIBUTOR, NONE and so on.
	AuthorAssociation string `json:"authorAssociation"`
}

// ByMaintainer reports whether the repo's owner, a member of its
// organization or a collaborator opened the discussion: only then is it the
// project's own word.
func (d Discussion) ByMaintainer() bool {
	switch d.AuthorAssociation {
	case "OWNER", "MEMBER", "COLLABORATOR":
		return true
	}
	return false
}

// Discussion reads a discussion. The REST API has none, so this asks
// GraphQL, which the connector forwards.
func (c *Client) Discussion(ctx context.Context, owner, repo string, number int) (Discussion, error) {
	in := map[string]any{
		"query":     `query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) { discussion(number: $number) { title url body createdAt authorAssociation } } }`,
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

// PullState is what became of a pull request: open, merged, or closed
// without merging.
func (c *Client) PullState(ctx context.Context, owner, repo string, number int) (string, error) {
	var r struct {
		State  string `json:"state"`
		Merged bool   `json:"merged"`
	}
	if err := retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, fmt.Sprintf("%s/pulls/%d", repoPath(owner, repo), number), nil, &r)
	}); err != nil {
		return "", err
	}
	switch {
	case r.Merged:
		return "merged", nil
	case r.State == "closed":
		return "closed", nil
	}
	return "open", nil
}

// UserRepo is one of the user's repos: an app Omnidelta can look after.
type UserRepo struct {
	Owner         string    `json:"owner"`
	Name          string    `json:"name"`
	Private       bool      `json:"private"`
	Fork          bool      `json:"fork"`
	Archived      bool      `json:"archived"`
	Description   string    `json:"description,omitempty"`
	Language      string    `json:"language,omitempty"`
	DefaultBranch string    `json:"defaultBranch"`
	PushedAt      time.Time `json:"pushedAt"`
	URL           string    `json:"url"`
}

// Repos lists the repos the connector's account owns, most recently pushed
// first, up to 500.
func (c *Client) Repos(ctx context.Context) ([]UserRepo, error) {
	var out []UserRepo
	for page := 1; page <= 5; page++ {
		var raw []struct {
			Name  string `json:"name"`
			Owner struct {
				Login string `json:"login"`
			} `json:"owner"`
			Private       bool      `json:"private"`
			Fork          bool      `json:"fork"`
			Archived      bool      `json:"archived"`
			Description   string    `json:"description"`
			Language      string    `json:"language"`
			DefaultBranch string    `json:"default_branch"`
			PushedAt      time.Time `json:"pushed_at"`
			HTMLURL       string    `json:"html_url"`
		}
		path := fmt.Sprintf("/user/repos?affiliation=owner&sort=pushed&per_page=100&page=%d", page)
		if err := retry(ctx, apiTimeout, func(ctx context.Context) error {
			return c.GW.JSON(ctx, provider, http.MethodGet, path, nil, &raw)
		}); err != nil {
			return nil, err
		}
		for _, r := range raw {
			out = append(out, UserRepo{Owner: r.Owner.Login, Name: r.Name, Private: r.Private, Fork: r.Fork, Archived: r.Archived,
				Description: r.Description, Language: r.Language, DefaultBranch: r.DefaultBranch, PushedAt: r.PushedAt, URL: r.HTMLURL})
		}
		if len(raw) < 100 {
			break
		}
	}
	return out, nil
}

// Owns reports whether the repo belongs to the connector's account, which
// may push to it: the only repos Omnidelta ever writes to.
func (c *Client) Owns(ctx context.Context, owner, repo string) (bool, error) {
	_, _, _, owned, err := c.ownership(ctx, owner, repo)
	return owned, err
}

// ownership reads who the connector acts as, the repo's default branch,
// whether that account owns the repo and may push to it, and whether GitHub
// shows the repo only to the people it is shared with. An internal repo is
// shown to its whole enterprise, so it does not count as private.
func (c *Client) ownership(ctx context.Context, owner, repo string) (login, branch string, private, owned bool, err error) {
	login, err = c.Login(ctx)
	if err != nil {
		return "", "", false, false, err
	}
	var r struct {
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
		Visibility    string `json:"visibility"`
		Owner         struct {
			Login string `json:"login"`
		} `json:"owner"`
		Permissions struct {
			Push bool `json:"push"`
		} `json:"permissions"`
	}
	if err := retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, repoPath(owner, repo), nil, &r)
	}); err != nil {
		return "", "", false, false, err
	}
	private = r.Private && (r.Visibility == "" || r.Visibility == "private")
	return login, r.DefaultBranch, private, strings.EqualFold(r.Owner.Login, login) && r.Permissions.Push, nil
}

// ErrNotOwner means the repo does not belong to the connector's account.
// Omnidelta writes only to repos the user owns.
var ErrNotOwner = errors.New("github: the repo is not yours, so nothing is written to it")

// Login returns the account the connector acts as.
func (c *Client) Login(ctx context.Context) (string, error) {
	var u struct {
		Login string `json:"login"`
	}
	err := retry(ctx, apiTimeout, func(ctx context.Context) error {
		return c.GW.JSON(ctx, provider, http.MethodGet, "/user", nil, &u)
	})
	if err == nil && u.Login == "" {
		err = errors.New("github: the connector's account has no login")
	}
	return u.Login, err
}

// Writer writes to one repo the user owns. Get one from ForOwnedRepo, which
// checks ownership first; there is no other way to write.
type Writer struct {
	do     func(ctx context.Context, method, path string, in, out any) error
	owner  string
	repo   string
	Branch string // the default branch
	// Private says GitHub shows the repo, and its pull requests, only to
	// the people it is shared with.
	Private bool

	As   string // who the writes appear as: the app's bot, or the connector's account
	App  *App   // set when writing as Omnidelta's app
	Note string // why the app was not used, when one is set up
}

// ForOwnedRepo returns a writer for owner/repo if the connector's account
// owns it and may push to it, and ErrNotOwner otherwise. With an app that is
// installed on the repo, the writer acts as the app, so pull requests show
// as Omnidelta's; otherwise it writes through the connector, as the owner.
func (c *Client) ForOwnedRepo(ctx context.Context, owner, repo string, app *App, hc *http.Client) (*Writer, error) {
	login, branch, private, owned, err := c.ownership(ctx, owner, repo)
	if err != nil {
		return nil, err
	}
	if !owned {
		return nil, ErrNotOwner
	}
	w := &Writer{owner: owner, repo: repo, Branch: branch, As: login, Private: private,
		do: func(ctx context.Context, method, path string, in, out any) error {
			return c.GW.JSON(ctx, provider, method, path, in, out)
		}}
	if app == nil {
		return w, nil
	}
	token, err := app.InstallationToken(ctx, hc, API, owner, repo)
	switch {
	case errors.Is(err, ErrNotInstalled):
		w.Note = fmt.Sprintf("Opened as %s: install the %s app on %s/%s to have pull requests opened by %s.", login, app.Name, owner, repo, app.BotName())
		return w, nil
	case err != nil:
		w.Note = fmt.Sprintf("Opened as %s: the %s app could not be used (%v).", login, app.Name, err)
		return w, nil
	}
	w.As, w.App = app.BotName(), app
	w.do = func(ctx context.Context, method, path string, in, out any) error {
		_, err := callJSON(ctx, hc, method, API+path, "token "+token, in, out)
		return err
	}
	return w, nil
}

func (w *Writer) call(ctx context.Context, method, path string, in, out any, retries bool) error {
	call := func(ctx context.Context) error { return w.do(ctx, method, repoPath(w.owner, w.repo)+path, in, out) }
	if !retries {
		ctx, cancel := context.WithTimeout(ctx, apiTimeout)
		defer cancel()
		return call(ctx)
	}
	return retry(ctx, apiTimeout, call)
}

// CommitTree returns the tree of a commit.
func (w *Writer) CommitTree(ctx context.Context, sha string) (string, error) {
	var c struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	err := w.call(ctx, http.MethodGet, "/git/commits/"+url.PathEscape(sha), nil, &c, true)
	return c.Tree.SHA, err
}

// CreateBlob stores a file's content and returns its SHA.
func (w *Writer) CreateBlob(ctx context.Context, data []byte) (string, error) {
	var out struct {
		SHA string `json:"sha"`
	}
	err := w.call(ctx, http.MethodPost, "/git/blobs", map[string]string{"content": base64.StdEncoding.EncodeToString(data), "encoding": "base64"}, &out, true)
	return out.SHA, err
}

// TreeEntry is one file of a new tree. A nil SHA deletes the file.
type TreeEntry struct {
	Path string  `json:"path"`
	Mode string  `json:"mode"`
	Type string  `json:"type"`
	SHA  *string `json:"sha"`
}

// CreateTree makes a tree from base with entries changed, and returns its SHA.
func (w *Writer) CreateTree(ctx context.Context, base string, entries []TreeEntry) (string, error) {
	var out struct {
		SHA string `json:"sha"`
	}
	err := w.call(ctx, http.MethodPost, "/git/trees", map[string]any{"base_tree": base, "tree": entries}, &out, true)
	return out.SHA, err
}

// CreateCommit makes a commit of tree on parent and returns its SHA. As the
// app, GitHub signs it and shows it as the app's.
func (w *Writer) CreateCommit(ctx context.Context, message, tree, parent string) (string, error) {
	var out struct {
		SHA string `json:"sha"`
	}
	err := w.call(ctx, http.MethodPost, "/git/commits", map[string]any{"message": message, "tree": tree, "parents": []string{parent}}, &out, true)
	return out.SHA, err
}

// CreateBranch points a new branch at sha.
func (w *Writer) CreateBranch(ctx context.Context, branch, sha string) error {
	return w.call(ctx, http.MethodPost, "/git/refs", map[string]string{"ref": "refs/heads/" + branch, "sha": sha}, nil, false)
}

// PullRequest is an opened pull request.
type PullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"html_url"`
	NodeID string `json:"node_id"` // GitHub's id for it, for GraphQL
}

// CreateDraftPR opens a pull request from head into the default branch, as
// a draft. Only auto-update, which the user turns on per app, takes one out
// of draft and merges it, and only after its tests pass.
func (w *Writer) CreateDraftPR(ctx context.Context, title, head, body string) (PullRequest, error) {
	var out PullRequest
	err := w.call(ctx, http.MethodPost, "/pulls", map[string]any{"title": title, "head": head, "base": w.Branch, "body": body, "draft": true}, &out, false)
	return out, err
}

// MarkReady takes a draft pull request out of draft, which GitHub requires
// before it can be merged.
func (w *Writer) MarkReady(ctx context.Context, nodeID string) error {
	in := map[string]any{
		"query":     `mutation($id: ID!) { markPullRequestReadyForReview(input: {pullRequestId: $id}) { pullRequest { isDraft } } }`,
		"variables": map[string]string{"id": nodeID},
	}
	var out struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	if err := w.do(ctx, http.MethodPost, "/graphql", in, &out); err != nil {
		return err
	}
	if len(out.Errors) > 0 {
		return fmt.Errorf("github: take the pull request out of draft: %s", out.Errors[0].Message)
	}
	return nil
}

// Forbidden reports whether GitHub refused a write for lack of permission,
// as it does when an app without the Workflows permission changes a CI
// workflow file.
func Forbidden(err error) bool {
	var se *StatusError
	var ge *gateway.StatusError
	return errors.As(err, &se) && se.Status == http.StatusForbidden || errors.As(err, &ge) && ge.Status == http.StatusForbidden
}

// StatusOf reports the HTTP status of GitHub's answer behind err, and the
// message GitHub gave with it, when err is such an answer.
func StatusOf(err error) (status int, message string, ok bool) {
	var se *StatusError
	var ge *gateway.StatusError
	var body string
	switch {
	case errors.As(err, &se):
		status, body = se.Status, se.Body
	case errors.As(err, &ge):
		status, body = ge.Status, ge.Body
	default:
		return 0, "", false
	}
	var answer struct {
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(body), &answer) == nil {
		message = strings.TrimSpace(answer.Message)
	}
	return status, message, true
}

// ErrNotMergeable means GitHub would not merge: branch protection, a
// required review or check, a conflict, or a head that moved since it was
// tested.
var ErrNotMergeable = errors.New("github would not merge the pull request")

// Merge squashes a pull request into the default branch, but only while its
// head is still sha, the commit that was tested. An empty title keeps
// GitHub's own: the pull request's title and number. It returns the merge
// commit.
func (w *Writer) Merge(ctx context.Context, number int, sha, title string) (string, error) {
	var out struct {
		SHA     string `json:"sha"`
		Merged  bool   `json:"merged"`
		Message string `json:"message"`
	}
	in := map[string]any{"merge_method": "squash", "sha": sha}
	if title != "" {
		in["commit_title"] = title
	}
	err := w.call(ctx, http.MethodPut, fmt.Sprintf("/pulls/%d/merge", number), in, &out, false)
	if err != nil {
		var se *StatusError
		var ge *gateway.StatusError
		if errors.As(err, &se) && (se.Status == http.StatusMethodNotAllowed || se.Status == http.StatusConflict) ||
			errors.As(err, &ge) && (ge.Status == http.StatusMethodNotAllowed || ge.Status == http.StatusConflict) {
			return "", fmt.Errorf("%w: %v", ErrNotMergeable, err)
		}
		return "", err
	}
	if !out.Merged {
		return "", fmt.Errorf("%w: %s", ErrNotMergeable, out.Message)
	}
	return out.SHA, nil
}

// Label is the label every pull request Omnidelta opens carries, in the
// brand's yellow.
var Label = struct{ Name, Color, Description string }{"omnidelta", "ffd31a", "Drafted by Omnidelta"}

// AddLabel puts the omnidelta label on a pull request, creating the label
// first if the repo lacks it.
func (w *Writer) AddLabel(ctx context.Context, number int) error {
	err := w.call(ctx, http.MethodPost, "/labels", map[string]string{"name": Label.Name, "color": Label.Color, "description": Label.Description}, nil, false)
	if err != nil && !alreadyExists(err) {
		return err
	}
	return w.call(ctx, http.MethodPost, fmt.Sprintf("/issues/%d/labels", number), map[string][]string{"labels": {Label.Name}}, nil, true)
}

func alreadyExists(err error) bool {
	var se *StatusError
	var ge *gateway.StatusError
	return errors.As(err, &se) && se.Status == http.StatusUnprocessableEntity ||
		errors.As(err, &ge) && ge.Status == http.StatusUnprocessableEntity
}
