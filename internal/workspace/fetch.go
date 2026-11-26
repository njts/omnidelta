package workspace

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Snapshot is a repo's files at one commit.
type Snapshot struct {
	Dir string // the repo's root folder
	SHA string // the commit, or "" when it is not known
}

// Fetcher makes the head of a repo's default branch available on disk.
type Fetcher interface {
	Fetch(ctx context.Context, owner, repo string) (Snapshot, error)
}

// TarballAPI is the part of the GitHub API a GitHub fetcher needs.
type TarballAPI interface {
	HeadSHA(ctx context.Context, owner, repo string) (string, error)
	Tarball(ctx context.Context, owner, repo, ref string) (io.ReadCloser, error)
}

var shaRE = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// GitHub fetches repos as tarballs from the GitHub API and keeps the newest
// snapshot of each under Root/owner/repo/sha.
type GitHub struct {
	API    TarballAPI
	Root   string
	Limits Limits
}

// Fetch returns the snapshot of the default branch's head, downloading it
// unless it is already on disk.
func (g *GitHub) Fetch(ctx context.Context, owner, repo string) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	sha, err := g.API.HeadSHA(ctx, owner, repo)
	if err != nil {
		return Snapshot{}, err
	}
	if !shaRE.MatchString(sha) {
		return Snapshot{}, fmt.Errorf("GitHub returned an unexpected commit id %q", sha)
	}
	base := filepath.Join(g.Root, strings.ToLower(owner), strings.ToLower(repo))
	dir := filepath.Join(base, sha)
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		return Snapshot{Dir: dir, SHA: sha}, nil
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return Snapshot{}, err
	}
	tmp, err := os.MkdirTemp(base, ".fetch-")
	if err != nil {
		return Snapshot{}, err
	}
	defer os.RemoveAll(tmp) // a no-op once renamed

	body, err := g.API.Tarball(ctx, owner, repo, sha)
	if err != nil {
		return Snapshot{}, err
	}
	defer body.Close()
	if _, err := Extract(body, tmp, g.Limits); err != nil {
		return Snapshot{}, fmt.Errorf("unpack %s/%s: %w", owner, repo, err)
	}
	if err := os.Rename(tmp, dir); err != nil {
		return Snapshot{}, err
	}
	prune(base, sha)
	return Snapshot{Dir: dir, SHA: sha}, nil
}

// SnapshotDir is where a repo's code is under root: the snapshot of the
// commit given, or, once a newer snapshot replaced it (a fix fetches the
// head it changes, and older snapshots are pruned), the newest one on
// disk. Empty when there is none.
func SnapshotDir(root, owner, repo, sha string) string {
	base := filepath.Join(root, strings.ToLower(owner), strings.ToLower(repo))
	if sha != "" {
		if fi, err := os.Stat(filepath.Join(base, sha)); err == nil && fi.IsDir() {
			return filepath.Join(base, sha)
		}
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return ""
	}
	newest := ""
	var at time.Time
	for _, e := range entries {
		if !e.IsDir() || !shaRE.MatchString(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if newest == "" || fi.ModTime().After(at) {
			newest, at = e.Name(), fi.ModTime()
		}
	}
	if newest == "" {
		return ""
	}
	return filepath.Join(base, newest)
}

// prune removes older snapshots of a repo.
func prune(base, keep string) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() != keep && shaRE.MatchString(e.Name()) {
			os.RemoveAll(filepath.Join(base, e.Name()))
		}
	}
}

// Dir serves repos from local folders, for development where no GitHub
// connector exists: owner/repo is read from Root/repo as it is on disk.
type Dir struct{ Root string }

// Fetch returns the folder for repo and the commit checked out in it.
func (d Dir) Fetch(_ context.Context, owner, repo string) (Snapshot, error) {
	dir := filepath.Join(d.Root, repo)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return Snapshot{}, fmt.Errorf("no local copy of %s/%s at %s", owner, repo, dir)
	}
	return Snapshot{Dir: dir, SHA: headSHA(dir)}, nil
}

// headSHA reads the checked-out commit from .git without running git.
func headSHA(dir string) string {
	gitDir := filepath.Join(dir, ".git")
	head, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(head))
	ref, ok := strings.CutPrefix(s, "ref: ")
	if !ok {
		return validSHA(s)
	}
	if !filepath.IsLocal(ref) {
		return ""
	}
	if b, err := os.ReadFile(filepath.Join(gitDir, filepath.FromSlash(ref))); err == nil {
		return validSHA(strings.TrimSpace(string(b)))
	}
	packed, err := os.ReadFile(filepath.Join(gitDir, "packed-refs"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(packed), "\n") {
		if sha, name, ok := strings.Cut(strings.TrimSpace(line), " "); ok && name == ref {
			return validSHA(sha)
		}
	}
	return ""
}

func validSHA(s string) string {
	if shaRE.MatchString(s) {
		return s
	}
	return ""
}
