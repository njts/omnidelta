package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/fly"
	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

// Shipper applies updates on its own and deploys apps.
type Shipper interface {
	DeployNow(ws model.Workspace) error
	Launch(ws model.Workspace) error
	AutoUpdate(ctx context.Context)
}

// repoCache keeps the user's repo list for a few minutes: it changes
// rarely, and each read costs GitHub calls.
type repoCache struct {
	mu    sync.Mutex
	at    time.Time
	repos []Repo
	err   error
}

const repoTTL = 5 * time.Minute

func (s *Server) userRepos(ctx context.Context, refresh bool) ([]Repo, error) {
	if s.repos == nil {
		return nil, errors.New("the GitHub connector is not available")
	}
	s.repoCache.mu.Lock()
	defer s.repoCache.mu.Unlock()
	if !refresh && !s.repoCache.at.IsZero() && time.Since(s.repoCache.at) < repoTTL {
		return s.repoCache.repos, s.repoCache.err
	}
	raw, err := s.repos(ctx)
	out := make([]Repo, 0, len(raw))
	for _, r := range raw {
		if r.Archived {
			continue // nothing can be updated in an archived repo
		}
		out = append(out, repoOf(r))
	}
	s.repoCache.at, s.repoCache.repos, s.repoCache.err = time.Now(), out, err
	return out, err
}

func repoOf(r github.UserRepo) Repo {
	return Repo{Owner: r.Owner, Name: r.Name, Private: r.Private, Fork: r.Fork, Archived: r.Archived, Description: r.Description,
		Language: r.Language, DefaultBranch: r.DefaultBranch, PushedAt: r.PushedAt, URL: r.URL}
}

func repoKey(owner, repo string) string { return strings.ToLower(owner + "/" + repo) }

func (s *Server) flyStatus(ctx context.Context) FlyStatus {
	org, _ := s.store.Setting(ctx, "fly_org")
	if org == "" {
		org = "personal"
	}
	return FlyStatus{Ready: s.fly != nil && s.fly.Ready(), Org: org}
}

// appOf fills in what the Apps list shows of a workspace.
func (s *Server) appOf(ctx context.Context, r Repo, ws *model.Workspace, counts map[int64]store.AppCount, deploys map[int64]model.Deploy) App {
	a := App{Repo: r}
	if ws == nil {
		return a
	}
	a.Workspace = ws
	c := counts[ws.ID]
	a.Updates, a.NeedsYou = c.Updates, c.NeedsYou
	if d, ok := deploys[ws.ID]; ok {
		a.Deploy = &d
	}
	a.Working, _ = s.store.WorkspaceBusy(ctx, ws.ID)
	return a
}

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	repos, repoErr := s.userRepos(ctx, r.URL.Query().Get("refresh") == "1")
	all, err := s.store.Workspaces(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	counts, err := s.store.AppCounts(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	deploys, err := s.store.LatestDeploys(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	byRepo := map[string]*model.Workspace{}
	for i := range all {
		byRepo[repoKey(all[i].Owner, all[i].Repo)] = &all[i]
	}
	out := Apps{Apps: []App{}, Others: []App{}, Fly: s.flyStatus(ctx)}
	listed := map[string]bool{}
	for _, rp := range repos {
		k := repoKey(rp.Owner, rp.Name)
		listed[k] = true
		out.Apps = append(out.Apps, s.appOf(ctx, rp, byRepo[k], counts, deploys))
	}
	for i := range all {
		ws := &all[i]
		if listed[repoKey(ws.Owner, ws.Repo)] {
			continue
		}
		rp := Repo{Owner: ws.Owner, Name: ws.Repo, URL: ws.URL()}
		if ws.ReportOnly {
			out.Others = append(out.Others, s.appOf(ctx, rp, ws, counts, deploys))
		} else {
			out.Apps = append(out.Apps, s.appOf(ctx, rp, ws, counts, deploys))
		}
	}
	if repoErr != nil {
		out.Problem = "Your repos could not be read from GitHub: " + repoErr.Error()
	}
	writeJSON(w, http.StatusOK, out)
}

// app finds the workspace and repo the path names. The workspace is nil
// when the repo was never watched.
func (s *Server) app(r *http.Request) (Repo, *model.Workspace, error) {
	owner, name := r.PathValue("owner"), r.PathValue("repo")
	rp := Repo{Owner: owner, Name: name, URL: "https://github.com/" + owner + "/" + name}
	if repos, err := s.userRepos(r.Context(), false); err == nil {
		for _, x := range repos {
			if repoKey(x.Owner, x.Name) == repoKey(owner, name) {
				rp = x
			}
		}
	}
	ws, err := s.store.WorkspaceByRepo(r.Context(), owner, name)
	if errors.Is(err, store.ErrNotFound) {
		return rp, nil, nil
	}
	if err != nil {
		return rp, nil, err
	}
	return rp, &ws, nil
}

func (s *Server) appAnswer(w http.ResponseWriter, r *http.Request, status int, rp Repo, ws *model.Workspace) {
	counts, err := s.store.AppCounts(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	deploys, err := s.store.LatestDeploys(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, status, s.appOf(r.Context(), rp, ws, counts, deploys))
}

func (s *Server) getApp(w http.ResponseWriter, r *http.Request) {
	rp, ws, err := s.app(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.appAnswer(w, r, http.StatusOK, rp, ws)
}

// changeApp turns Watch and Auto-update on or off, and links the app to a
// Fly.io app. Watching a repo for the first time adds and maps it; its
// stack is confirmed as mapped, and can be changed later.
func (s *Server) changeApp(w http.ResponseWriter, r *http.Request) {
	var req AppChange
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	rp, ws, err := s.app(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	on := func(b *bool) bool { return b != nil && *b }
	if ws == nil {
		if !on(req.Watching) && !on(req.AutoUpdate) {
			writeError(w, http.StatusConflict, "watch the app first")
			return
		}
		added, err := s.addWorkspace(ctx, r.PathValue("owner"), r.PathValue("repo"))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		ws = &added
	}
	if on(req.AutoUpdate) && ws.ReportOnly {
		writeError(w, http.StatusConflict, "auto-update needs a repo you own: this one is watched in report-only mode")
		return
	}
	if req.FlyApp != nil && *req.FlyApp != "" && !fly.ValidName(*req.FlyApp) {
		writeError(w, http.StatusBadRequest, "that is not a Fly.io app name")
		return
	}
	updated := *ws
	if req.Watching != nil {
		if updated, err = s.store.SetWatching(ctx, ws.ID, *req.Watching); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if req.AutoUpdate != nil {
		if updated, err = s.store.SetAutoUpdate(ctx, ws.ID, *req.AutoUpdate); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if req.FlyApp != nil {
		config, source := "", "chosen"
		if *req.FlyApp == updated.FlyApp {
			config, source = updated.FlyConfig, updated.FlySource
		}
		if *req.FlyApp == "" {
			source = ""
		}
		if updated, err = s.store.SetFlyApp(ctx, ws.ID, *req.FlyApp, config, source); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	// A watched app that was mapped but never confirmed is confirmed now,
	// and its sources are looked for.
	if updated.Watching && updated.MapState == model.MapStateMapped && updated.ConfirmedAt == nil {
		if updated, err = s.store.ConfirmStack(ctx, ws.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		s.findSources(ws.ID)
	}
	s.hub.Publish(WorkspaceUpdated(updated))
	if updated.AutoUpdate && s.ship != nil {
		go s.ship.AutoUpdate(context.WithoutCancel(ctx))
	}
	s.appAnswer(w, r, http.StatusOK, rp, &updated)
}

func (s *Server) deployApp(w http.ResponseWriter, r *http.Request) { s.startDeploy(w, r, false) }

func (s *Server) launchApp(w http.ResponseWriter, r *http.Request) { s.startDeploy(w, r, true) }

func (s *Server) startDeploy(w http.ResponseWriter, r *http.Request, launch bool) {
	rp, ws, err := s.app(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ws == nil {
		writeError(w, http.StatusConflict, "watch the app first")
		return
	}
	if s.ship == nil {
		writeError(w, http.StatusServiceUnavailable, "deploying needs the GitHub connector, a Claude credential and a Sprites token")
		return
	}
	if launch {
		err = s.ship.Launch(*ws)
	} else {
		err = s.ship.DeployNow(*ws)
	}
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.appAnswer(w, r, http.StatusAccepted, rp, ws)
}

// closedShown is how many closed updates of an app the board shows.
const closedShown = 30

// updates lists every watched app's open updates, the most urgent first.
func (s *Server) updates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	all, err := s.store.Workspaces(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	deploys, err := s.store.LatestDeploys(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	withClosed := r.URL.Query().Get("closed") != ""
	out := Updates{Apps: []AppUpdates{}, UpToDate: []string{}}
	for _, ws := range all {
		if !ws.Watching {
			continue
		}
		out.Watching++
		au, upToDate, err := s.appUpdates(ctx, ws, withClosed, deploys)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if upToDate {
			out.UpToDate = append(out.UpToDate, ws.FullName())
		}
		if len(au.Updates) > 0 || len(au.Closed) > 0 {
			out.Apps = append(out.Apps, au)
		}
	}
	sort.SliceStable(out.Apps, func(i, j int) bool {
		// The user's own apps first; repos of others, watched in
		// report-only mode, after them.
		if ri, rj := out.Apps[i].Workspace.ReportOnly, out.Apps[j].Workspace.ReportOnly; ri != rj {
			return rj
		}
		ui, uj := urgency(out.Apps[i]), urgency(out.Apps[j])
		if ui != uj {
			return ui < uj
		}
		return len(out.Apps[i].Updates) > len(out.Apps[j].Updates)
	})
	writeJSON(w, http.StatusOK, out)
}

// appUpdates is one app's open updates, and with withClosed the ones closed
// lately, each named as its stack names the dependency. upToDate says the
// app is mapped, idle and has no open update.
func (s *Server) appUpdates(ctx context.Context, ws model.Workspace, withClosed bool, deploys map[int64]model.Deploy) (AppUpdates, bool, error) {
	cards, err := s.store.OpenUpdates(ctx, ws.ID)
	if err != nil {
		return AppUpdates{}, false, err
	}
	var closed []model.Card
	if withClosed {
		if closed, err = s.store.ClosedUpdates(ctx, ws.ID, closedShown); err != nil {
			return AppUpdates{}, false, err
		}
	}
	working, _ := s.store.WorkspaceBusy(ctx, ws.ID)
	au := AppUpdates{Workspace: ws, Updates: make([]Update, 0, len(cards)), Working: working}
	upToDate := len(cards) == 0 && ws.ConfirmedAt != nil && !working
	if len(cards) == 0 && len(closed) == 0 {
		return au, upToDate, nil
	}
	items, err := s.store.StackItems(ctx, ws.ID)
	if err != nil {
		return AppUpdates{}, false, err
	}
	names := map[string]model.StackItem{}
	for _, it := range items {
		k := it.DepKey()
		if old, ok := names[k]; !ok || it.Direct && !old.Direct {
			names[k] = it
		}
	}
	update := func(c model.Card) Update {
		u := Update{Card: c, Name: c.Dependency}
		if it, ok := names[c.Dependency]; ok {
			u.Name, u.Current = it.Label, it.Version
		} else if _, after, ok := strings.Cut(c.Dependency, ":"); ok {
			u.Name = after
		}
		return u
	}
	if d, ok := deploys[ws.ID]; ok {
		au.Deploy = &d
	}
	for _, c := range cards {
		au.Updates = append(au.Updates, update(c))
	}
	for _, c := range closed {
		au.Closed = append(au.Closed, update(c))
	}
	return au, upToDate, nil
}

// urgency ranks an app by its most urgent update: breaking, then dated,
// then the rest.
func urgency(a AppUpdates) int {
	best := 3
	for _, u := range a.Updates {
		switch u.Card.Verdict {
		case model.VerdictBreaking:
			best = min(best, 0)
		case model.VerdictActByDate:
			best = min(best, 1)
		case model.VerdictWorthImplementing:
			best = min(best, 2)
		}
	}
	return best
}

func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.Activity(r.Context(), 150)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if list == nil {
		list = []model.Activity{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) flyApps(w http.ResponseWriter, r *http.Request) {
	if s.fly == nil || !s.fly.Ready() {
		writeError(w, http.StatusConflict, "add a Fly.io token in Settings first")
		return
	}
	st := s.flyStatus(r.Context())
	apps, err := s.fly.Apps(r.Context(), st.Org)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	out := make([]FlyApp, 0, len(apps))
	for _, a := range apps {
		out = append(out, FlyApp{Name: a.Name, Machines: a.Machines})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getFly(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.flyStatus(r.Context()))
}

// setFly keeps the Fly.io org and, when given, a token, once a call with
// it works. The token is written to the secrets folder and never sent back.
func (s *Server) setFly(w http.ResponseWriter, r *http.Request) {
	var req FlySettings
	if !readJSON(w, r, &req) {
		return
	}
	if s.fly == nil {
		writeError(w, http.StatusServiceUnavailable, "deploying is not available on this server")
		return
	}
	req.Org = strings.TrimSpace(req.Org)
	if req.Org == "" {
		req.Org = "personal"
	}
	if !fly.ValidName(req.Org) {
		writeError(w, http.StatusBadRequest, "that is not a Fly.io organization name")
		return
	}
	if req.Token != "" {
		if err := s.fly.Check(r.Context(), req.Org, strings.TrimSpace(req.Token)); err != nil {
			writeError(w, http.StatusBadRequest, "Fly.io did not accept the token: "+err.Error())
			return
		}
		if err := s.fly.SaveToken(req.Token); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := s.store.SetSetting(r.Context(), "fly_org", req.Org); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.flyStatus(r.Context()))
}
