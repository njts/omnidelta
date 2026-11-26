package api

import "testing"

func TestProblemsAreWhatStopsWork(t *testing.T) {
	c := Connections{Items: []Connection{
		{Key: "github", Name: "GitHub", Required: true, Status: ConnectionStatusOK},
		{Key: "claude", Name: "Claude", Required: true, Status: ConnectionStatusFailing, Detail: "limit reached"},
		{Key: "exa", Name: "Exa", Status: ConnectionStatusMissing, Fallback: "Registries only."},
		{Key: "pinecone", Name: "Pinecone", Status: ConnectionStatusFailing, Detail: "403", Fallback: "Names and versions only."},
	}}
	got := problems(c)
	if len(got) != 2 {
		t.Fatalf("problems = %+v, want Claude and Pinecone", got)
	}
	if got[0].Name != "Claude" || got[0].Status != ConnectionStatusFailing || got[0].Detail != "limit reached" || got[0].Effect != "No release note is read and no fix is drafted." {
		t.Errorf("Claude: %+v", got[0])
	}
	// An optional connection that is set up and fails says what Omnidelta does instead.
	if got[1].Name != "Pinecone" || got[1].Effect != "Meanwhile: Names and versions only." {
		t.Errorf("Pinecone: %+v", got[1])
	}
	if len(problems(Connections{})) != 0 {
		t.Error("problems before any check")
	}
}
