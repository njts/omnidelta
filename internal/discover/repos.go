package discover

import (
	"context"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var githubRepoRE = regexp.MustCompile(`^(?:git\+)?(?:https?|git|ssh)?:?/*(?:[^@/]+@)?(?:www\.)?github\.com[:/]([A-Za-z0-9-]+)/([A-Za-z0-9._-]+?)(?:\.git)?(?:[/#?].*)?$`)

// githubRepo reads a GitHub owner and repo from the many ways registries
// write a repository: "git+https://github.com/o/r.git", "git@github.com:o/r",
// "github:o/r", or a link into the repo.
func githubRepo(s string) (owner, repo string, ok bool) {
	s = strings.TrimSpace(s)
	if rest, found := strings.CutPrefix(s, "github:"); found {
		s = "https://github.com/" + rest
	}
	mm := githubRepoRE.FindStringSubmatch(s)
	if mm == nil {
		return "", "", false
	}
	return mm[1], mm[2], true
}

// repoFromLinks finds the GitHub repo among a registry's links, preferring
// those labelled as the source.
func repoFromLinks(links map[string]string) (string, string, bool) {
	labels := make([]string, 0, len(links))
	for l := range links {
		labels = append(labels, l)
	}
	sort.Slice(labels, func(i, j int) bool {
		ri, rj := repoLabelRank(labels[i]), repoLabelRank(labels[j])
		if ri != rj {
			return ri < rj
		}
		return labels[i] < labels[j]
	})
	for _, l := range labels {
		if owner, repo, ok := githubRepo(links[l]); ok {
			return owner, repo, true
		}
	}
	return "", "", false
}

var sourceLabelRE = regexp.MustCompile(`(?i)^(repository|source|source code|code|github|repo)$`)

func repoLabelRank(label string) int {
	switch {
	case sourceLabelRE.MatchString(label):
		return 0
	case strings.EqualFold(label, "homepage"):
		return 1
	}
	return 2
}

var changelogLabelRE = regexp.MustCompile(`(?i)change|release|history|news|what'?s.?new`)

// linkCandidates are the registry links labelled as changelogs or release
// notes, such as PyPI's "Changelog" project URL.
func linkCandidates(links map[string]string, ecosystem string) []candidate {
	labels := make([]string, 0, len(links))
	for l := range links {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	var out []candidate
	for _, l := range labels {
		u := links[l]
		if !changelogLabelRE.MatchString(l) || !isHTTP(u) {
			continue
		}
		kind := "page"
		if strings.Contains(strings.ToLower(u), "/releases") {
			kind = "releases"
		} else if changelogFile(u) {
			kind = "changelog"
		}
		out = append(out, candidate{url: u, kind: kind, title: l, foundBy: ecosystem + " project URL " + l})
	}
	return out
}

func isHTTP(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

var changelogNameRE = regexp.MustCompile(`(?i)^(changelog|changes|history|news|releases|release[-_]notes|whatsnew)(\.(md|rst|txt|markdown))?$`)

func changelogFile(u string) bool {
	i := strings.LastIndex(u, "/")
	return i >= 0 && changelogNameRE.MatchString(u[i+1:])
}

// repoCandidates are a GitHub repo's changelog files at its root and its
// releases page, when it publishes releases. Without a GitHub connector the
// releases page is offered unchecked.
func (f *Finder) repoCandidates(ctx context.Context, owner, repo, foundBy string) []candidate {
	base := "https://github.com/" + owner + "/" + repo
	if f.Repos == nil {
		return []candidate{{url: base + "/releases", kind: "releases", title: owner + "/" + repo + " releases", foundBy: foundBy}}
	}
	var out []candidate
	if branch, files, err := f.Repos.RootFiles(ctx, owner, repo); err == nil {
		for _, name := range files {
			if changelogNameRE.MatchString(name) {
				out = append(out, candidate{url: base + "/blob/" + url.PathEscape(branch) + "/" + url.PathEscape(name), kind: "changelog",
					title: owner + "/" + repo + " " + name, foundBy: "changelog file in " + owner + "/" + repo})
			}
		}
	}
	if ok, err := f.Repos.HasReleases(ctx, owner, repo); err == nil && ok {
		out = append(out, candidate{url: base + "/releases", kind: "releases", title: owner + "/" + repo + " releases", foundBy: foundBy})
	}
	return out
}
