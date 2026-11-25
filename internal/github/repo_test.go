package github

import "testing"

func TestParseRepo(t *testing.T) {
	tests := []struct {
		in          string
		owner, repo string
		ok          bool
	}{
		{"njts/omnidelta-demo", "njts", "omnidelta-demo", true},
		{"github.com/njts/omnidelta-demo", "njts", "omnidelta-demo", true},
		{"https://github.com/njts/omnidelta-demo", "njts", "omnidelta-demo", true},
		{"https://github.com/njts/omnidelta-demo.git", "njts", "omnidelta-demo", true},
		{"https://www.github.com/njts/omnidelta-demo/", "njts", "omnidelta-demo", true},
		{"git@github.com:njts/omnidelta-demo.git", "njts", "omnidelta-demo", true},
		{"  njts/repo.name_x  ", "njts", "repo.name_x", true},
		{"https://gitlab.com/njts/omnidelta-demo", "", "", false},
		{"https://github.com/njts", "", "", false},
		{"https://github.com/njts/omnidelta-demo/tree/main", "", "", false},
		{"njts/..", "", "", false},
		{"-bad/repo", "", "", false},
		{"owner/re po", "", "", false},
		{"", "", "", false},
	}
	for _, tt := range tests {
		owner, repo, err := ParseRepo(tt.in)
		if (err == nil) != tt.ok {
			t.Errorf("ParseRepo(%q) error = %v, want ok=%v", tt.in, err, tt.ok)
			continue
		}
		if owner != tt.owner || repo != tt.repo {
			t.Errorf("ParseRepo(%q) = %q, %q; want %q, %q", tt.in, owner, repo, tt.owner, tt.repo)
		}
	}
}
