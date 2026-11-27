package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

func TestPublicSpriteNameKeepsTheConnectorsOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		ok   bool
	}{
		{"", true},
		{"omnidelta-live", true},
		{"crumb-live-2", true},
		{"omnidelta-main", false},
		{"omnidelta-main-live", false},
		{"Omnidelta-Live", false},
		{"live page", false},
		{"-live", false},
		{strings.Repeat("a", 64), false},
	} {
		err := PublicSpriteName(tc.name, "omnidelta-main")
		if (err == nil) != tc.ok {
			t.Errorf("PublicSpriteName(%q) = %v, want ok %v", tc.name, err, tc.ok)
		}
		if err != nil && !errors.Is(err, ErrSpriteName) {
			t.Errorf("PublicSpriteName(%q) = %v, want ErrSpriteName", tc.name, err)
		}
	}
	if MainSprite("") != "omnidelta-main" || MainSprite("mine") != "mine" {
		t.Error("MainSprite does not fall back to the install's name")
	}
}

func TestLiveShowsTheChosenAppsAloneAndNoFailureWords(t *testing.T) {
	s, st, _ := newAPI(t)
	ctx := context.Background()
	app := func(repo string, theirs bool) model.Workspace {
		t.Helper()
		ws, err := st.CreateWorkspace(ctx, "acme", repo)
		if err != nil {
			t.Fatal(err)
		}
		// A repo starts as someone else's until its owner is known.
		if ws, err = st.SetReportOnly(ctx, ws.ID, theirs); err != nil {
			t.Fatal(err)
		}
		if ws, err = st.SetWatching(ctx, ws.ID, true); err != nil {
			t.Fatal(err)
		}
		return ws
	}
	shop := app("shop", false)
	blog := app("blog", false)
	app("theirs", true)

	failed := addCard(t, st, shop.ID, model.Card{Title: "stripe 13", Kind: model.KindAPIChange, Verdict: model.VerdictBreaking,
		Confidence: 0.9, Column: model.ColumnDoIt, Dependency: "PyPI:stripe"})
	run, err := st.StartRun(ctx, failed.ID, "Drafting")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, run, store.RunEnd{Failed: true, Step: "Running api at /home/sprite/repo", Error: "token abc rejected"}); err != nil {
		t.Fatal(err)
	}
	addCard(t, st, blog.ID, model.Card{Title: "flask 3", Kind: model.KindAPIChange, Verdict: model.VerdictBreaking,
		Confidence: 0.9, Column: model.ColumnNew, Dependency: "PyPI:flask"})

	// Only your own apps, and never a name that would get the connectors.
	if rec := call(t, s, http.MethodPut, "/api/settings/live", `{"apps":["acme/theirs"],"sprite":"omnidelta-live"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("someone else's repo: status %d, want 400", rec.Code)
	}
	if rec := call(t, s, http.MethodPut, "/api/settings/live", `{"apps":["acme/shop"],"sprite":"omnidelta-main-live"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a name with the connectors' prefix: status %d, want 400", rec.Code)
	}
	rec := call(t, s, http.MethodPut, "/api/settings/live", `{"apps":["acme/shop","acme/shop"],"sprite":"omnidelta-live"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings: status %d: %s", rec.Code, rec.Body)
	}
	if got := decode[LiveStatus](t, rec); strings.Join(got.Settings.Apps, ",") != "acme/shop" || got.Ready {
		t.Errorf("settings = %+v, want the shop once, and not ready without a publisher", got)
	}

	live := decode[Live](t, call(t, s, http.MethodGet, "/api/live", ""))
	if len(live.Apps) != 1 || live.Apps[0].Workspace.Repo != "shop" {
		t.Fatalf("apps = %+v, want the shop alone", live.Apps)
	}
	if live.Agent.Apps != 1 {
		t.Errorf("agent counts %d apps, want the shop's alone", live.Agent.Apps)
	}
	for _, u := range append(live.Apps[0].Updates, live.Apps[0].Closed...) {
		if w := u.Card.Work; w != nil && (w.Error != "" || w.Step != "") {
			t.Errorf("a failed run's words reach the public page: %+v", w)
		}
	}
	body := call(t, s, http.MethodGet, "/api/live", "").Body.String()
	for _, secret := range []string{"token abc", "/home/sprite", "flask", "theirs"} {
		if strings.Contains(body, secret) {
			t.Errorf("the public page carries %q", secret)
		}
	}
}
