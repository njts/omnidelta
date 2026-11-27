package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

// Live is what the public page shows, as GET /api/live answers it: the apps
// chosen for it and nothing of any other. The agent's counts are theirs
// alone; no connection's details, failure's words or mapping error is in it.
type Live struct {
	At    time.Time        `json:"at"`
	Agent Agent            `json:"agent"`
	Apps  []AppUpdates     `json:"apps"`
	Log   []model.Activity `json:"log"`
}

// LiveSettings is what the public page shows and where it is served.
type LiveSettings struct {
	Apps   []string `json:"apps"`   // owner/repo of the apps it shows: your own watched apps only
	Sprite string   `json:"sprite"` // the Sprite that serves it, such as omnidelta-live
}

// LiveState is how the public page is doing, as its publisher last saw it.
type LiveState struct {
	PushedAt string `json:"pushedAt,omitempty"` // RFC 3339: when its Sprite last got the page
	Problem  string `json:"problem,omitempty"`  // why the last push failed
	URL      string `json:"url,omitempty"`      // the Sprite's URL
	Public   bool   `json:"public"`             // the URL opens without signing in
}

// LiveStatus is the answer of GET /api/settings/live.
type LiveStatus struct {
	Settings LiveSettings `json:"settings"`
	State    LiveState    `json:"state"`
	Ready    bool         `json:"ready"` // the page can be pushed: the Sprites token is there
}

// LivePublisher pushes the public page to its Sprite.
type LivePublisher interface {
	Kick()            // pushes the page soon
	State() LiveState // how it went last
	// SetPublic opens the Sprite's URL to anyone, or closes it to your
	// organization again.
	SetPublic(ctx context.Context, public bool) error
}

// liveKey is where the public page's settings are kept, as JSON.
const liveKey = "live"

// LiveSettingsOf reads the public page's settings; the zero value shows nothing.
func LiveSettingsOf(ctx context.Context, get func(context.Context, string) (string, error)) (LiveSettings, error) {
	out := LiveSettings{Apps: []string{}}
	v, err := get(ctx, liveKey)
	if err != nil || v == "" {
		return out, err
	}
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return LiveSettings{Apps: []string{}}, err
	}
	if out.Apps == nil {
		out.Apps = []string{}
	}
	return out, nil
}

// liveShown is how many log entries the public page carries.
const liveShown = 40

// live answers GET /api/live: the public page's data, for its publisher and
// for a preview.
func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	out, err := s.liveSnapshot(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) liveSnapshot(ctx context.Context) (Live, error) {
	set, err := LiveSettingsOf(ctx, s.store.Setting)
	if err != nil {
		return Live{}, err
	}
	all, err := s.store.Workspaces(ctx)
	if err != nil {
		return Live{}, err
	}
	// Only your own watched apps: a repo you do not own is never shown in public.
	var shown []model.Workspace
	var ids []int64
	for _, ws := range all {
		if ws.Watching && !ws.ReportOnly && slices.Contains(set.Apps, ws.FullName()) {
			shown = append(shown, ws)
			ids = append(ids, ws.ID)
		}
	}
	f, err := s.store.AgentFor(ctx, time.Now().Add(-7*24*time.Hour), ids)
	if err != nil {
		return Live{}, err
	}
	out := Live{At: time.Now().UTC(), Agent: s.agentOf(ctx, f), Apps: []AppUpdates{}, Log: []model.Activity{}}
	deploys, err := s.store.LatestDeploys(ctx)
	if err != nil {
		return Live{}, err
	}
	for _, ws := range shown {
		au, _, err := s.appUpdates(ctx, ws, true, deploys)
		if err != nil {
			return Live{}, err
		}
		out.Apps = append(out.Apps, scrubApp(au))
	}
	log, err := s.store.Activity(ctx, 300)
	if err != nil {
		return Live{}, err
	}
	for _, a := range log {
		if slices.Contains(ids, a.WorkspaceID) && len(out.Log) < liveShown {
			if a.Kind == model.ActivityKindFailed {
				a.Detail = "" // a failure's own words may name internals
			}
			out.Log = append(out.Log, a)
		}
	}
	return out, nil
}

// scrubApp leaves out what the public page must not carry: a mapping
// error, and the words of a failed run or deploy.
func scrubApp(au AppUpdates) AppUpdates {
	au.Workspace.MapError = ""
	scrub := func(list []Update) []Update {
		out := make([]Update, len(list))
		for i, u := range list {
			if u.Card.Work != nil {
				w := *u.Card.Work
				w.Error = ""
				if w.State == "failed" {
					w.Step = ""
				}
				u.Card.Work = &w
			}
			out[i] = u
		}
		return out
	}
	au.Updates, au.Closed = scrub(au.Updates), scrub(au.Closed)
	if au.Deploy != nil {
		d := *au.Deploy
		d.Error = ""
		au.Deploy = &d
	}
	return au
}

// liveSettings answers GET /api/settings/live.
func (s *Server) liveSettings(w http.ResponseWriter, r *http.Request) {
	set, err := LiveSettingsOf(r.Context(), s.store.Setting)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := LiveStatus{Settings: set, Ready: s.livePage != nil}
	if s.livePage != nil {
		out.State = s.livePage.State()
	}
	writeJSON(w, http.StatusOK, out)
}

// setLiveSettings answers PUT /api/settings/live, and pushes the page with them.
func (s *Server) setLiveSettings(w http.ResponseWriter, r *http.Request) {
	var req LiveSettings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "the settings are not valid JSON")
		return
	}
	req.Sprite = strings.TrimSpace(req.Sprite)
	if err := PublicSpriteName(req.Sprite, MainSprite(s.sprite)); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	all, err := s.store.Workspaces(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	apps := []string{}
	for _, name := range req.Apps {
		i := slices.IndexFunc(all, func(ws model.Workspace) bool { return ws.FullName() == name })
		if i < 0 || all[i].ReportOnly {
			writeError(w, http.StatusBadRequest, name+" is not one of your own apps")
			return
		}
		if !slices.Contains(apps, name) {
			apps = append(apps, name)
		}
	}
	req.Apps = apps
	b, err := json.Marshal(req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.SetSetting(r.Context(), liveKey, string(b)); err != nil {
		s.fail(w, r, err)
		return
	}
	if s.livePage != nil {
		s.livePage.Kick()
	}
	s.liveSettings(w, r)
}

// setLivePublic answers POST /api/settings/live/public: {"public": true}
// opens the page's URL to anyone; false closes it to your organization.
func (s *Server) setLivePublic(w http.ResponseWriter, r *http.Request) {
	if s.livePage == nil {
		writeError(w, http.StatusConflict, "the public page needs the Sprites token")
		return
	}
	var req struct {
		Public bool `json:"public"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "the request is not valid JSON")
		return
	}
	if err := s.livePage.SetPublic(r.Context(), req.Public); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.liveSettings(w, r)
}

// MainSprite is the name connectors are granted to, as a prefix: the
// Sprite Omnidelta runs on, or the name it installs as.
func MainSprite(sprite string) string {
	if sprite == "" {
		return "omnidelta-main"
	}
	return sprite
}

// ErrSpriteName means a Sprite name the public page may not use.
var ErrSpriteName = errors.New("not a name the public page may use")

// PublicSpriteName checks the name of the Sprite that serves the public
// page. Connectors are granted to Sprites by the main Sprite's name as a
// prefix, so a name that starts with it would reach them: it is refused,
// as is anything that is not a Sprite name. Empty turns the page off.
func PublicSpriteName(name, main string) error {
	if name == "" {
		return nil
	}
	if len(name) > 63 || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" || strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
		return fmt.Errorf("%w: use lower-case letters, digits and hyphens", ErrSpriteName)
	}
	if main != "" && strings.HasPrefix(name, main) {
		return fmt.Errorf("%w: it must not start with %s, which would give it the connectors", ErrSpriteName, main)
	}
	return nil
}
