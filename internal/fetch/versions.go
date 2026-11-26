package fetch

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Version is the numeric part of a version string: 1.2.3 of "v1.2.3-rc.1".
type Version struct {
	Major, Minor, Patch int
	Pre                 bool // a pre-release, such as -rc.1 or b2
}

var versionRE = regexp.MustCompile(`^[vV]?(\d+)(?:\.(\d+))?(?:\.(\d+))?([-.]?(?:a|b|rc|alpha|beta|pre|dev)[\w.]*)?`)

// ParseVersion reads a version from a tag or a version string, ignoring a
// leading v and anything after the numbers but a pre-release marker. A
// number too large for an int is not a version.
func ParseVersion(s string) (Version, bool) {
	mm := versionRE.FindStringSubmatch(strings.TrimSpace(s))
	if mm == nil {
		return Version{}, false
	}
	var n [3]int
	for i, part := range mm[1:4] {
		if part == "" {
			continue
		}
		v, err := strconv.Atoi(part)
		if err != nil {
			return Version{}, false
		}
		n[i] = v
	}
	return Version{Major: n[0], Minor: n[1], Patch: n[2], Pre: mm[4] != ""}, true
}

// Less orders versions; a pre-release comes before its release.
func (v Version) Less(w Version) bool {
	if v.Major != w.Major {
		return v.Major < w.Major
	}
	if v.Minor != w.Minor {
		return v.Minor < w.Minor
	}
	if v.Patch != w.Patch {
		return v.Patch < w.Patch
	}
	return v.Pre && !w.Pre
}

var (
	breakingRE = regexp.MustCompile(`(?i)breaking|⚠|backwards?[- ]incompatible|\bremoved?\b|no longer|drop(?:ped|s)? support|end[- ]of[- ]life|\beol\b|deprecat|sunset|migrat|renamed`)
	securityRE = regexp.MustCompile(`(?i)security|vulnerab|\bcve-\d|\bghsa-|injection|prototype pollution|\bredos\b|\bxss\b|\bcsrf\b`)
)

// Select keeps the entries newer than the version in use, and of those the
// ones most likely to matter, up to n:
//  1. the first release of each later major version (of each minor, below 1.0);
//  2. entries that mention security fixes;
//  3. entries that mention breaking changes, removals, deprecations or migrations.
//
// Other entries are left out of a first read. Without a known version in
// use, entries from the last year are ranked the same way.
func Select(entries []Entry, used string, n int) []Entry {
	u, known := ParseVersion(used)
	cutoff := time.Now().AddDate(-1, 0, 0)
	type ranked struct {
		e    Entry
		v    Version
		rank int
	}
	var keep []ranked
	seen := map[string]bool{}
	for _, e := range entries {
		v, ok := ParseVersion(e.Version)
		if known && ok && !u.Less(v) {
			continue
		}
		if (!known || !ok) && !e.Published.IsZero() && e.Published.Before(cutoff) {
			continue
		}
		key := e.Version
		if key == "" {
			key = e.ID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		text := e.Title + "\n" + e.Docs[0].Text
		rank := 3
		switch {
		case ok && !v.Pre && v.Patch == 0 && (v.Minor == 0 && v.Major > u.Major || v.Major == 0 && v.Minor > u.Minor):
			rank = 0
		case securityRE.MatchString(text):
			rank = 1
		case breakingRE.MatchString(text):
			rank = 2
		}
		if rank < 3 {
			keep = append(keep, ranked{e, v, rank})
		}
	}
	sort.SliceStable(keep, func(i, j int) bool {
		if keep[i].rank != keep[j].rank {
			return keep[i].rank < keep[j].rank
		}
		return keep[j].v.Less(keep[i].v) // newest first
	})
	out := make([]Entry, 0, min(n, len(keep)))
	for i := 0; i < len(keep) && i < n; i++ {
		out = append(out, keep[i].e)
	}
	return out
}

// Section is one version's part of a changelog.
type Section struct {
	Version string
	Heading string
	Date    time.Time
	Text    string
}

var (
	mdHeadingRE  = regexp.MustCompile(`^(#{1,3})\s+(.*)$`)
	rstUnderRE   = regexp.MustCompile(`^[-=~^*]{3,}\s*$`)
	headingVerRE = regexp.MustCompile(`^(?:\[)?(?i:version\s+|release\s+)?[vV]?(\d+\.\d+(?:\.\d+)?(?:[-.]?(?:a|b|rc|alpha|beta|post|dev)[\w.]*)?)\b`)
	dateRE       = regexp.MustCompile(`(\d{4}-\d{2}-\d{2})`)
)

// ParseChangelog splits a Markdown or reStructuredText changelog into its
// version sections, newest first as written.
func ParseChangelog(text string) []Section {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	type head struct {
		line, level int
		version     string
		heading     string
	}
	var heads []head
	for i, l := range lines {
		if mm := mdHeadingRE.FindStringSubmatch(l); mm != nil {
			if v := headingVersion(mm[2]); v != "" {
				heads = append(heads, head{i, len(mm[1]), v, strings.TrimSpace(mm[2])})
			}
			continue
		}
		if i+1 < len(lines) && rstUnderRE.MatchString(lines[i+1]) && strings.TrimSpace(l) != "" {
			if v := headingVersion(l); v != "" {
				heads = append(heads, head{i, 2, v, strings.TrimSpace(l)})
			}
		}
	}
	var out []Section
	for i, h := range heads {
		end := len(lines)
		if i+1 < len(heads) {
			end = heads[i+1].line
		}
		body := strings.TrimSpace(strings.Join(lines[h.line:end], "\n"))
		s := Section{Version: h.version, Heading: h.heading, Text: body}
		if mm := dateRE.FindString(h.heading); mm != "" {
			s.Date, _ = time.Parse("2006-01-02", mm)
		}
		out = append(out, s)
	}
	return out
}

// headingVersion reads the version a changelog heading names, as in
// "## [3.59.0](...) (2026-11-24)", "## 1.0.0 (2023-11-06)" or "Version 2.2.2".
func headingVersion(h string) string {
	h = strings.TrimSpace(h)
	if mm := headingVerRE.FindStringSubmatch(h); mm != nil {
		return mm[1]
	}
	return ""
}
