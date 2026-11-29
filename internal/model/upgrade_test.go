package model

import "testing"

func TestUpgradeGroupsChangesByVersionOrElseByVerdict(t *testing.T) {
	for _, tt := range []struct {
		name string
		card Card
		want string
	}{
		{"no dependency stands alone", Card{Verdict: VerdictBreaking}, ""},
		{"a version names the upgrade", Card{Dependency: "PyPI:requests", Target: "2.32.0", Verdict: VerdictIgnore}, "PyPI:requests|2.32.0"},
		{"without a version, the verdict does", Card{Dependency: "github-actions:runner", Verdict: VerdictActByDate}, "github-actions:runner||act_by_date"},
	} {
		if got := tt.card.Upgrade(); got != tt.want {
			t.Errorf("%s: Upgrade() = %q, want %q", tt.name, got, tt.want)
		}
	}
	// Two versions of a change of one dependency are two upgrades; so are two verdicts without a version.
	a := Card{Dependency: "PyPI:stripe", Verdict: VerdictIgnore}
	b := Card{Dependency: "PyPI:stripe", Verdict: VerdictBreaking}
	if a.Upgrade() == b.Upgrade() {
		t.Errorf("changes with different verdicts and no version share the upgrade %q", a.Upgrade())
	}
}
