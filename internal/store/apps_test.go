package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

func TestAppCountsCountUpgradesAsTheUpdatesPageShowsThem(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, err := s.CreateWorkspace(ctx, "njts", "demo")
	if err != nil {
		t.Fatal(err)
	}
	add := func(dep, target string, v model.Verdict, col model.Column) {
		t.Helper()
		if _, err := s.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: dep + " " + target, Kind: model.KindAPIChange,
			Verdict: v, Confidence: 0.8, Column: col, Dependency: dep, Target: target}); err != nil {
			t.Fatal(err)
		}
	}
	// One upgrade with two changes: its row shows the more urgent one.
	add("npm:lodash", "4.18.0", model.VerdictWorthImplementing, model.ColumnNew)
	add("npm:lodash", "4.18.0", model.VerdictIgnore, model.ColumnNeedsYou)
	add("PyPI:flask", "3.1.3", model.VerdictWorthImplementing, model.ColumnNeedsYou)
	add("runtime:python", "", model.VerdictBreaking, model.ColumnNew)
	add("runtime:node", "", model.VerdictBreaking, model.ColumnDone)

	counts, err := s.AppCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := counts[ws.ID]; got.Updates != 3 || got.NeedsYou != 1 {
		t.Errorf("counts = %+v, want 3 updates, 1 for you to decide", got)
	}
}

func TestMovingAnUpgradeTakesItsOtherChangesAlong(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, err := s.CreateWorkspace(ctx, "njts", "demo")
	if err != nil {
		t.Fatal(err)
	}
	add := func(dep, target string, col model.Column) model.Card {
		t.Helper()
		c, err := s.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: dep + " " + target, Kind: model.KindAPIChange,
			Verdict: model.VerdictWorthImplementing, Confidence: 0.8, Column: col, Dependency: dep, Target: target})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	lead := add("npm:axios", "1.0.0", model.ColumnNeedsYou)
	sib := add("npm:axios", "1.0.0", model.ColumnNew)
	worked := add("npm:axios", "1.0.0", model.ColumnNew) // has a run of its own: it moves only by itself
	if _, err := s.StartRun(ctx, worked.ID, "Drafting"); err != nil {
		t.Fatal(err)
	}
	other := add("npm:axios", "1.1.0", model.ColumnNew) // another version: another upgrade
	column := func(id int64) model.Column {
		t.Helper()
		c, err := s.Card(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return c.Column
	}

	moved, others, err := s.MoveUpgrade(ctx, lead.ID, model.ColumnDismissed)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Column != model.ColumnDismissed || len(others) != 1 || others[0] != sib.ID {
		t.Fatalf("skipping moved %v and others %v, want the card and %d", moved.Column, others, sib.ID)
	}
	if column(worked.ID) != model.ColumnNew || column(other.ID) != model.ColumnNew {
		t.Errorf("a change with its own run, or of another version, moved with the upgrade")
	}

	// Bringing it back brings back what was skipped with it.
	if _, others, err = s.MoveUpgrade(ctx, lead.ID, model.ColumnNew); err != nil {
		t.Fatal(err)
	}
	if len(others) != 1 || column(sib.ID) != model.ColumnNew {
		t.Errorf("bringing back moved %v; the other change is in %s", others, column(sib.ID))
	}
}

// Several sources can report one change with no version: such changes are
// one update while they have the same verdict, shown with the run that has
// a pull request for them, and skipped together.
func TestChangesWithNoVersionAreOneUpdatePerVerdict(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, err := s.CreateWorkspace(ctx, "njts", "demo")
	if err != nil {
		t.Fatal(err)
	}
	add := func(dep string, v model.Verdict, col model.Column) model.Card {
		t.Helper()
		c, err := s.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: dep, Kind: model.KindDeprecation,
			Verdict: v, Confidence: 0.8, Column: col, Dependency: dep})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	run := func(c model.Card) {
		t.Helper()
		if _, err := s.StartRun(ctx, c.ID, "Drafting"); err != nil {
			t.Fatal(err)
		}
	}
	// The runner's label change, from three sources; one of them is being drafted.
	drafting := add("github-actions:runner", model.VerdictActByDate, model.ColumnDoIt)
	run(drafting)
	add("github-actions:runner", model.VerdictActByDate, model.ColumnNew)
	add("github-actions:runner", model.VerdictActByDate, model.ColumnNew)
	// Two stripe changes it would ignore, and one it calls breaking.
	ignored := add("PyPI:stripe", model.VerdictIgnore, model.ColumnNeedsYou)
	sibling := add("PyPI:stripe", model.VerdictIgnore, model.ColumnNeedsYou)
	breaking := add("PyPI:stripe", model.VerdictBreaking, model.ColumnNeedsYou)
	// Two openai changes, each with a run of its own: two rows.
	run(add("PyPI:openai", model.VerdictBreaking, model.ColumnDoIt))
	run(add("PyPI:openai", model.VerdictBreaking, model.ColumnDoIt))

	counts, err := s.AppCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := counts[ws.ID].Updates; got != 5 {
		t.Errorf("%d updates, want 5: the runner, stripe ignored, stripe breaking and two openai runs", got)
	}

	_, others, err := s.MoveUpgrade(ctx, ignored.ID, model.ColumnDismissed)
	if err != nil {
		t.Fatal(err)
	}
	if len(others) != 1 || others[0] != sibling.ID {
		t.Errorf("skipping moved %v along, want only %d", others, sibling.ID)
	}
	if c, _ := s.Card(ctx, breaking.ID); c.Column != model.ColumnNeedsYou {
		t.Errorf("the change with another verdict moved to %s", c.Column)
	}
}

func TestClosedUpdatesLeaveOutWhatTheDeciderSetAside(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, err := s.CreateWorkspace(ctx, "njts", "demo")
	if err != nil {
		t.Fatal(err)
	}
	add := func(title string, v model.Verdict, col model.Column) model.Card {
		t.Helper()
		c, err := s.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: title, Kind: model.KindAPIChange,
			Verdict: v, Confidence: 0.8, Column: col, Dependency: "npm:" + title, Target: "2.0.0"})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	add("merged", model.VerdictWorthImplementing, model.ColumnDone)
	add("set-aside", model.VerdictIgnore, model.ColumnDismissed) // the decider's call, never a person's
	add("skipped", model.VerdictBreaking, model.ColumnDismissed)
	unsure := add("unsure-skipped", model.VerdictIgnore, model.ColumnNeedsYou)
	if _, err := s.MoveCard(ctx, unsure.ID, model.ColumnDismissed); err != nil {
		t.Fatal(err)
	}
	add("open", model.VerdictBreaking, model.ColumnNew)

	cards, err := s.ClosedUpdates(ctx, ws.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range cards {
		got = append(got, c.Title)
	}
	if strings.Join(got, ",") != "unsure-skipped,skipped,merged" {
		t.Errorf("closed updates = %v, want the one skipped last first, then skipped, then merged", got)
	}
}

func TestAgentCountsWhatItWatchesAndItsWeek(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, err := s.CreateWorkspace(ctx, "acme", "shop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{
		{Kind: model.ItemKindLibrary, Ecosystem: "PyPI", Name: "stripe", Label: "stripe", Version: "5.5.0", Direct: true},
		{Kind: model.ItemKindLibrary, Ecosystem: "PyPI", Name: "flask", Label: "Flask", Version: "2.2.2", Direct: true},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfirmStack(ctx, ws.ID); err != nil {
		t.Fatal(err)
	}
	c, err := s.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: "stripe 13", Kind: model.KindAPIChange,
		Verdict: model.VerdictBreaking, Confidence: 0.9, Column: model.ColumnNew, Dependency: "PyPI:stripe", Target: "13.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(ctx, c.ID, "Drafting"); err != nil {
		t.Fatal(err)
	}

	f, err := s.Agent(ctx, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if f.Apps != 1 || f.Dependencies != 2 || f.Updates != 1 || f.Drafted != 1 || f.Merged != 0 {
		t.Errorf("facts = %+v, want 1 app, 2 dependencies, 1 update, 1 fix drafted", f)
	}
	later, err := s.Agent(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if later.Updates != 0 || later.Drafted != 0 || later.Dependencies != 2 {
		t.Errorf("since an hour from now: %+v, want no work, the same stack", later)
	}
}

func TestAgentForCountsTheNamedAppsAlone(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	app := func(repo, dep string) model.Workspace {
		t.Helper()
		ws, err := s.CreateWorkspace(ctx, "acme", repo)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{
			{Kind: model.ItemKindLibrary, Ecosystem: "PyPI", Name: dep, Label: dep, Version: "1.0.0", Direct: true},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ConfirmStack(ctx, ws.ID); err != nil {
			t.Fatal(err)
		}
		c, err := s.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: dep + " 2", Kind: model.KindAPIChange,
			Verdict: model.VerdictBreaking, Confidence: 0.9, Column: model.ColumnNew, Dependency: "PyPI:" + dep, Target: "2.0.0"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.StartRun(ctx, c.ID, "Drafting"); err != nil {
			t.Fatal(err)
		}
		return ws
	}
	shop := app("shop", "stripe")
	app("blog", "flask")

	since := time.Now().Add(-time.Hour)
	all, err := s.Agent(ctx, since)
	if err != nil {
		t.Fatal(err)
	}
	one, err := s.AgentFor(ctx, since, []int64{shop.ID})
	if err != nil {
		t.Fatal(err)
	}
	if all.Apps != 2 || all.Dependencies != 2 || all.Updates != 2 || all.Drafted != 2 {
		t.Errorf("every app: %+v, want 2 apps, 2 dependencies, 2 updates, 2 drafted", all)
	}
	if one.Apps != 1 || one.Dependencies != 1 || one.Updates != 1 || one.Drafted != 1 {
		t.Errorf("the shop alone: %+v, want 1 app, 1 dependency, 1 update, 1 drafted", one)
	}
	if none, err := s.AgentFor(ctx, since, nil); err != nil || none != (AgentFacts{}) {
		t.Errorf("no apps named: %+v, %v, want nothing counted", none, err)
	}
}

func TestAgentSettingsKeepWhatWasSetOverTheDefaults(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	got, err := s.AgentSettings(ctx)
	if err != nil || got.FixModel != "claude-opus-5-5" || got.CheckHours != 1 {
		t.Fatalf("before any change: %+v, %v", got, err)
	}
	got.Paused, got.CheckHours, got.FixModel = true, 6, "claude-sonnet-5-5"
	if err := s.SetAgentSettings(ctx, got); err != nil {
		t.Fatal(err)
	}
	// An option stored before it existed reads as its default.
	if err := s.SetSetting(ctx, "agent", `{"paused":true,"checkHours":6,"fixModel":"claude-sonnet-5-5"}`); err != nil {
		t.Fatal(err)
	}
	back, err := s.AgentSettings(ctx)
	if err != nil || !back.Paused || back.CheckHours != 6 || back.FixModel != "claude-sonnet-5-5" || back.TestMinutes != 15 {
		t.Errorf("read back: %+v, %v", back, err)
	}
	bad := back
	bad.FixTurns = 1
	if s.SetAgentSettings(ctx, bad) == nil {
		t.Error("kept settings out of range")
	}
}
