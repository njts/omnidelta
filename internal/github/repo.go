// Package github talks to GitHub. Inside a Sprite every API call goes
// through the GitHub connector, so no GitHub token is held anywhere.
package github

import (
	"errors"
	"regexp"
	"strings"
)

var (
	ownerRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	repoRE  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// ErrBadRepo is returned for input that is not a GitHub repo reference.
var ErrBadRepo = errors.New("not a GitHub repo: use github.com/owner/repo")

// ParseRepo accepts "owner/repo", "github.com/owner/repo",
// "https://github.com/owner/repo(.git)" and "git@github.com:owner/repo.git".
func ParseRepo(s string) (owner, repo string, err error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "git@github.com:")
	for _, p := range []string{"https://", "http://"} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.TrimPrefix(s, "www.")
	s = strings.TrimPrefix(s, "github.com/")
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")

	parts := strings.Split(s, "/")
	if len(parts) != 2 {
		return "", "", ErrBadRepo
	}
	owner, repo = parts[0], parts[1]
	if !ownerRE.MatchString(owner) || !repoRE.MatchString(repo) || repo == "." || repo == ".." {
		return "", "", ErrBadRepo
	}
	return owner, repo, nil
}
