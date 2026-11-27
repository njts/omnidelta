// Command omnidelta is the Omnidelta agent: the board server and its
// operational commands.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/njts/omnidelta/internal/api"
	"github.com/njts/omnidelta/internal/claude"
	"github.com/njts/omnidelta/internal/decide"
	"github.com/njts/omnidelta/internal/discover"
	"github.com/njts/omnidelta/internal/doctor"
	"github.com/njts/omnidelta/internal/eol"
	"github.com/njts/omnidelta/internal/extract"
	"github.com/njts/omnidelta/internal/fetch"
	"github.com/njts/omnidelta/internal/fix"
	"github.com/njts/omnidelta/internal/fly"
	"github.com/njts/omnidelta/internal/gateway"
	"github.com/njts/omnidelta/internal/github"
	livepage "github.com/njts/omnidelta/internal/live"
	"github.com/njts/omnidelta/internal/meaning"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/objstore"
	"github.com/njts/omnidelta/internal/options"
	"github.com/njts/omnidelta/internal/pinecone"
	"github.com/njts/omnidelta/internal/sched"
	"github.com/njts/omnidelta/internal/server"
	"github.com/njts/omnidelta/internal/setup"
	"github.com/njts/omnidelta/internal/stack"
	"github.com/njts/omnidelta/internal/store"
	"github.com/njts/omnidelta/internal/ui"
	"github.com/njts/omnidelta/internal/vuln"
	"github.com/njts/omnidelta/internal/watch"
	"github.com/njts/omnidelta/internal/workers"
	"github.com/njts/omnidelta/internal/workspace"

	sprites "github.com/superfly/sprites-go"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const (
	fixModel    = "claude-opus-5-5"
	readerModel = "claude-haiku-5-5"
	spritesAPI  = "https://api.sprites.dev"
	mainSprite  = "omnidelta-main"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "doctor":
		err = runDoctor(os.Args[2:])
	case "live":
		err = serveLive(os.Args[2:])
	case "version":
		fmt.Println(version)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "omnidelta:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: omnidelta <command> [flags]

commands:
  serve     run the board
  doctor    check connectors, the Claude token and the Sprites token (run on the main Sprite)
  live      serve the public page, on a Sprite of its own (see Settings, Public page)
  version   print the build version`)
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", ":8080", "listen address")
	dataDir := fs.String("data", "data", "directory for the SQLite database and repo snapshots")
	repos := fs.String("repos", "", "development only: read owner/repo from this folder's repo subfolder instead of GitHub")
	secrets := fs.String("secrets", "/home/sprite/omnidelta/secrets", "folder holding the Claude credential, the Sprites token and the GitHub App's key, mode 600")
	claudeToken := fs.String("claude-token", "", "file holding the Claude subscription token (default: claude_token in -secrets)")
	anthropicKey := fs.String("anthropic-key", "", "file holding a Console API key, used instead of the subscription token (default: anthropic_api_key in -secrets)")
	spritesToken := fs.String("sprites-token", "", "file holding the Sprites API token, for worker Sprites (default: sprites_token in -secrets)")
	fs.Parse(args)
	if *claudeToken == "" {
		*claudeToken = filepath.Join(*secrets, "claude_token")
	}
	if *anthropicKey == "" {
		*anthropicKey = filepath.Join(*secrets, "anthropic_api_key")
	}
	if *spritesToken == "" {
		*spritesToken = filepath.Join(*secrets, "sprites_token")
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	tokenFile, keyFile, err := claudeCredential(*claudeToken, *anthropicKey)
	if err != nil {
		log.Error("no Claude credential is used", "err", err)
	}
	hasClaude := tokenFile != "" || keyFile != ""
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(*dataDir, "omnidelta.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	// The agent's settings: every part below reads them as it works.
	live := &options.Live{}
	if saved, err := st.AgentSettings(context.Background()); err == nil {
		live.Set(saved)
	} else {
		log.Warn("agent settings not read: using the defaults", "err", err)
	}
	thresholds := func() decide.Thresholds {
		o := live.Get()
		th := decide.DefaultThresholds
		th.Verdict = float64(o.SurePercent) / 100
		th.Reachability = float64(o.SurePercent) / 100
		th.OfficialYes = float64(o.SourcePercent) / 100
		th.Meaning = float64(o.MeaningPercent) / 100
		return th
	}

	// Cancelling the base context ends open event streams and running
	// mappings, so shutdown does not wait on them.
	base, cancelBase := context.WithCancel(context.Background())
	hub := api.NewHub()
	var fetcher workspace.Fetcher = &workspace.GitHub{API: github.NewClient(), Root: filepath.Join(*dataDir, "repos"), Limits: workspace.DefaultLimits}
	if *repos != "" {
		fetcher = workspace.Dir{Root: *repos}
	}
	// After each mapping: set once the services it hands work to exist.
	var afterMap func(model.Workspace)
	runner := stack.New(base, st, fetcher, log, func(ws model.Workspace) {
		hub.Publish(api.WorkspaceUpdated(ws))
		if afterMap != nil && ws.MapState == model.MapStateMapped {
			afterMap(ws)
		}
	})
	defer runner.Wait() // after cancelBase below, before the store closes

	// Connectors only exist inside a Sprite; elsewhere everything that needs
	// one falls back or is skipped.
	gw := gateway.New()
	lookup, cancelLookup := context.WithTimeout(base, 15*time.Second)
	conns, err := gw.Connections(lookup)
	cancelLookup()
	if err != nil {
		log.Warn("no connectors: GitHub, Jev and search are not available", "err", err)
		conns = map[string]gateway.Connection{}
	}
	_, hasGitHub := conns["github"]
	_, hasExa := conns["exa"]
	_, hasPinecone := conns["pinecone"]
	var ghClient *github.Client
	if hasGitHub {
		ghClient = github.NewClient()
	}
	var exa *discover.Exa
	if hasExa {
		exa = &discover.Exa{GW: gw}
	}

	// Reading sources: fetch, keep snapshots, and have Claude list changes.
	objects := chooseObjects(base, conns, gw, *dataDir, log)
	reading := &fetch.Fetcher{Web: fetch.NewWeb()}
	if ghClient != nil {
		reading.GitHub = ghClient
	}
	if exa != nil {
		reading.Pages = exa
	}
	decider := chooseDecider(conns, gw, tokenFile, keyFile, live, log)
	var onCard func(model.Card) // set once fixes can be drafted
	watcher := &watch.Watcher{Store: st, Fetch: reading, Objects: objects, Log: log, Decider: decider, ThresholdsOf: thresholds,
		RepoDir: func(ws model.Workspace) string {
			if *repos != "" {
				return filepath.Join(*repos, ws.Repo)
			}
			return workspace.SnapshotDir(filepath.Join(*dataDir, "repos"), ws.Owner, ws.Repo, ws.CommitSHA)
		},
		OnCard: func(c model.Card) {
			hub.Publish(api.Event{Type: api.EventTypeCardCreated, WorkspaceID: c.WorkspaceID, Card: &c})
			if onCard != nil {
				onCard(c)
			}
		},
		// Known vulnerabilities and end-of-life dates are public records
		// read directly; neither needs a credential.
		Vulns:      &vuln.Client{HTTP: &http.Client{}},
		Lifecycles: &eol.Client{HTTP: &http.Client{}},
	}
	if hasPinecone && decider != nil {
		// Code no name leads to is searched by meaning, each app's code kept
		// in a Pinecone index; Jev judges what the search finds.
		watcher.Meaning = &meaning.Finder{Store: st, Vectors: pinecone.NewClient(gw), Log: log}
		watcher.MeaningOn = func() bool { return live.Get().MeaningSearch }
		log.Info("code searched by meaning in Pinecone", "index", pinecone.DefaultIndex)
	}
	if hasClaude {
		// Long release notes take a while to read; six minutes covers the largest.
		watcher.Reader = &extract.Reader{Runner: claude.Runner{TokenFile: tokenFile, KeyFile: keyFile, Model: readerModel,
			ModelOf: func() string { return live.Get().ReaderModel }, Timeout: 6 * time.Minute}}
	} else {
		log.Warn("no Claude credential: sources are fetched but not read")
	}
	watching := watch.NewRunner(base, watcher, log, func(id int64, rep watch.Report) {
		hub.Publish(api.Event{Type: api.EventTypeChangesFound, WorkspaceID: id})
	})
	defer watching.Wait()

	var sources api.SourceFinder
	var finding *discover.Runner
	if decider != nil {
		var repoAPI discover.RepoAPI
		if ghClient != nil {
			repoAPI = ghClient
		}
		var search discover.Searcher
		if exa != nil {
			search = exa
		}
		finder := discover.NewFinder(repoAPI, search, decider)
		finder.ThresholdsOf = thresholds
		finding = discover.NewRunner(base, st, finder, log, func(id int64) {
			hub.Publish(api.Event{Type: api.EventTypeStackUpdated, WorkspaceID: id})
		})
		finding.OnDone = func(id int64) { watching.Start(id) } // read new sources at once
		defer finding.Wait()
		sources = finding
	}

	// Omnidelta's own GitHub App, when one has been created: pull requests
	// then come from it rather than from the connector's account.
	apps := &github.AppHolder{}
	if app, err := github.LoadApp(*secrets); err == nil {
		apps.Set(app)
		log.Info("pull requests by the GitHub app", "app", app.BotName())
	} else if !errors.Is(err, github.ErrNoApp) {
		log.Warn("github app not loaded", "err", err)
	}
	var appSetup *setup.GitHubApp
	if ghClient != nil {
		appSetup = &setup.GitHubApp{Dir: *secrets, Holder: apps, HTTP: &http.Client{Timeout: 30 * time.Second}, Owner: ghClient.Login, Log: log}
	}

	// Deploys to Fly.io need an org deploy token in the secrets folder.
	flyClient := &fly.Client{HTTP: &http.Client{Timeout: 30 * time.Second}, TokenFile: filepath.Join(*secrets, "fly_token")}

	// Fixes need GitHub, a Claude token and the Sprites API for workers.
	var fixes api.Fixes
	var fixing *fix.Service
	tok, tokErr := os.ReadFile(*spritesToken)
	// The public page goes to a Sprite of its own, with the Sprites token.
	var publisher *livepage.Publisher
	var livePage api.LivePublisher // a nil pointer in it would not be a nil interface
	if tokErr == nil {
		publisher = &livepage.Publisher{
			Snapshot: func(ctx context.Context) ([]byte, error) { return selfGet(ctx, *addr, "/api/live") },
			Settings: func(ctx context.Context) (api.LiveSettings, error) { return api.LiveSettingsOf(ctx, st.Setting) },
			Sprites:  livepage.API{Client: sprites.New(strings.TrimSpace(string(tok)))},
			Main:     spriteName(),
			Every:    2 * time.Minute,
			Log:      log,
		}
		livePage = publisher
	}
	if ghClient != nil && hasClaude && tokErr == nil {
		factory := &workers.Sprites{Client: sprites.New(strings.TrimSpace(string(tok)))}
		fixing = &fix.Service{Store: st, GitHub: ghClient, Apps: apps, Fetch: fetcher, Objects: objects, Log: log,
			Fixer: &workers.Fixer{Factory: factory, TokenFile: tokenFile, KeyFile: keyFile, Model: fixModel, ClaudeVersion: workers.ClaudeVersion,
				Options: func() (string, int) { o := live.Get(); return o.FixModel, o.FixTurns }},
			Tester:  &workers.Tester{Factory: factory, LimitOf: live.TestLimit},
			Options: live.Get,
			HTTP:    &http.Client{Timeout: 30 * time.Second},
			Notify: func(c model.Card) {
				hub.Publish(api.Event{Type: api.EventTypeCardUpdated, WorkspaceID: c.WorkspaceID, Card: &c})
			},
			Deployer:  &workers.Deployer{Factory: factory, TokenFile: flyClient.TokenFile},
			Fly:       flyClient,
			NotifyApp: func(ws model.Workspace) { hub.Publish(api.WorkspaceUpdated(ws)) },
		}
		fixing.Init(base)
		// A new card may be the next update of an app that updates itself.
		onCard = func(model.Card) { go fixing.AutoUpdate(base) }
		defer fixing.Wait()
		fixes = fixing
	} else {
		log.Warn("fixes are not drafted: they need the GitHub connector, a Claude credential and a Sprites token")
	}

	// Draft pull requests are followed so a merged one moves its card to
	// Done. A private Sprite cannot receive GitHub's webhooks, so they are
	// read: every 30 seconds while someone has a board open, and on each
	// tick otherwise.
	var reviews *fix.Reviews
	if ghClient != nil {
		reviews = &fix.Reviews{Store: st, GitHub: ghClient, Log: log, Notify: func(c model.Card) {
			hub.Publish(api.Event{Type: api.EventTypeCardUpdated, WorkspaceID: c.WorkspaceID, Card: &c})
		}}
		go func() {
			// Pull requests are followed only on repos known to be the
			// user's, so ownership is settled first.
			checkOwnership(base, st, ghClient, hub, log)
			reviews.Check(base)
			t := time.NewTicker(30 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-base.Done():
					return
				case <-t.C:
					if hub.Watching() {
						reviews.Check(base)
					}
				}
			}
		}()
	}

	// Each tick starts what is due for every confirmed workspace and keeps
	// the Sprite awake until that work is done.
	var awake atomic.Bool
	busy := func() bool {
		return watching.Busy() || finding != nil && finding.Busy() || fixing != nil && fixing.Busy()
	}
	ticker := &sched.Ticker{Log: log, EveryOf: live.CheckEvery, Tick: func(ctx context.Context) {
		if reviews != nil {
			go reviews.Check(base) // outlives the tick that started it
		}
		// A paused agent starts nothing on its own; a person can still ask.
		forced := sched.Forced(ctx)
		if live.Get().Paused && !forced {
			log.Info("tick: the agent is paused")
			return
		}
		// Sources are read once a period, whoever wakes the Sprite meanwhile.
		if forced || checkDue(ctx, st, live.CheckEvery()) {
			st.SetSetting(ctx, checkedKey, time.Now().UTC().Format(time.RFC3339))
			all, err := st.WorkspaceSummaries(ctx)
			if err != nil {
				log.Error("tick: list workspaces", "err", err)
				return
			}
			for _, ws := range all {
				if ws.ConfirmedAt == nil || !ws.Watching {
					continue
				}
				if finding != nil {
					finding.Start(ws.ID)
				}
				watching.Start(ws.ID)
			}
		}
		if fixing != nil {
			go fixing.AutoUpdate(base)
		}
		if awake.CompareAndSwap(false, true) {
			go func() {
				defer awake.Store(false)
				time.Sleep(2 * time.Second) // let the work start before checking it
				sched.KeepAwake(base, log, "omnidelta-work", busy)
			}()
		}
	}}
	defer cancelBase()

	// What a restart would cut short, for the health check a deploy reads.
	inProgress := func() []string {
		var out []string
		if fixing != nil && fixing.Busy() {
			out = append(out, "drafting fixes")
		}
		if watching.Busy() {
			out = append(out, "checking sources")
		}
		if finding != nil && finding.Busy() {
			out = append(out, "finding sources")
		}
		return out
	}
	var owners api.Owners // without the GitHub connector, every new repo is report-only
	if ghClient != nil {
		owners = ghClient
	}
	checks := &setup.Connections{Run: func(ctx context.Context) []doctor.Result {
		return doctor.Run(ctx, doctor.Config{Gateway: gw, Claude: claude.Runner{TokenFile: tokenFile, KeyFile: keyFile, Model: readerModel},
			SpritesTokenFile: *spritesToken, SpritesAPI: spritesAPI, MainSprite: spriteName(), HTTP: &http.Client{Timeout: 30 * time.Second},
			FlyReady: flyClient.Ready,
			FlyCheck: func(ctx context.Context) (string, error) {
				org, _ := st.Setting(ctx, "fly_org")
				if org == "" {
					org = "personal"
				}
				apps, err := flyClient.Apps(ctx, org)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("%d apps in the %s organization.", len(apps), org), nil
			}})
	}}
	// The latest check outlives a restart, so the agent's page can say what
	// stops work without checking again: a check calls each service.
	checks.Save = func(c api.Connections) {
		if b, err := json.Marshal(c); err == nil {
			if err := st.SetSetting(context.WithoutCancel(base), connectionsKey, string(b)); err != nil {
				log.Warn("connections: keep the check", "err", err)
			}
		}
	}
	if v, _ := st.Setting(base, connectionsKey); v != "" {
		var last api.Connections
		if json.Unmarshal([]byte(v), &last) == nil {
			checks.Seed(last)
		}
	}
	// A watched app is confirmed as mapped, and linked to its Fly.io app:
	// the one its fly.toml names, or the one named like the repo.
	afterMap = func(ws model.Workspace) {
		ctx := context.WithoutCancel(base)
		if ws.Watching && ws.ConfirmedAt == nil {
			if confirmed, err := st.ConfirmStack(ctx, ws.ID); err == nil {
				hub.Publish(api.WorkspaceUpdated(confirmed))
				if finding != nil {
					finding.Start(ws.ID)
				}
			}
		}
		if ws.FlyApp == "" {
			linkFly(ctx, st, flyClient, ws, filepath.Join(*dataDir, "repos", strings.ToLower(ws.Owner), strings.ToLower(ws.Repo), ws.CommitSHA), *repos, log)
		}
	}
	var repoList func(context.Context) ([]github.UserRepo, error)
	var ship api.Shipper
	if ghClient != nil {
		repoList = ghClient.Repos
	}
	if fixing != nil {
		ship = fixing
	}
	handler, err := server.New(server.Config{Store: st, Hub: hub, Mapper: runner, Sources: sources, Ticker: ticker, Checker: watching,
		Fixes: fixes, Setup: appSetup, Conns: checks, Log: log, Version: version, App: ui.Built(), Busy: inProgress, Owners: owners,
		Repos: repoList, Ship: ship, Fly: flyClient, Options: live, Meaning: watcher.Meaning != nil, Decider: deciderName(decider), Sprite: onSprite(),
		Connectors: connectorNames(conns), LivePage: livePage})
	if err != nil {
		return err
	}
	runner.Resume(base)
	go ticker.Run(base)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return base },
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		cancelBase()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()

	if publisher != nil {
		// Its data comes from this server, so the first push waits for it to listen.
		go func() {
			select {
			case <-base.Done():
				return
			case <-time.After(5 * time.Second):
			}
			publisher.Run(base)
		}()
	}

	log.Info("omnidelta listening", "addr", *addr, "version", version)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// selfGet reads one of this server's own answers, on this machine.
func selfGet(ctx context.Context, addr, path string) ([]byte, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+path, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", path, res.StatusCode)
	}
	return b, nil
}

// serveLive serves the public page from the data the agent writes to dir,
// on a Sprite of its own that holds no credentials.
func serveLive(args []string) error {
	fs := flag.NewFlagSet("live", flag.ExitOnError)
	addr := fs.String("addr", ":8080", "listen address")
	dir := fs.String("dir", livepage.Dir, "directory the agent writes the page's data to")
	fs.Parse(args)
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	handler, err := server.NewLive(*dir, ui.Built(), log)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	log.Info("omnidelta public page listening", "addr", *addr, "dir", *dir, "version", version)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// checkOwnership asks GitHub, at start, whether the user owns each watched
// repo: a repo changes hands rarely, and every repo is report-only until a
// check says otherwise. A failed check leaves a repo as it was.
func checkOwnership(ctx context.Context, st *store.Store, gh *github.Client, hub *api.Hub, log *slog.Logger) {
	all, err := st.Workspaces(ctx)
	if err != nil {
		log.Error("ownership: list workspaces", "err", err)
		return
	}
	for _, ws := range all {
		owned, err := gh.Owns(ctx, ws.Owner, ws.Repo)
		if err != nil {
			log.Warn("ownership: could not check", "repo", ws.FullName(), "err", err)
			continue
		}
		if owned == !ws.ReportOnly {
			continue
		}
		updated, err := st.SetReportOnly(ctx, ws.ID, !owned)
		if err != nil {
			log.Error("ownership: save", "repo", ws.FullName(), "err", err)
			continue
		}
		log.Info("ownership checked", "repo", ws.FullName(), "report_only", !owned)
		hub.Publish(api.Event{Type: api.EventTypeWorkspaceUpdated, WorkspaceID: ws.ID, Workspace: &updated})
	}
}

func hasToken(file string) bool {
	fi, err := os.Stat(file)
	return err == nil && fi.Mode().IsRegular()
}

// chooseObjects keeps snapshots in Tigris when its connector reaches this
// Sprite, and on local disk otherwise.
func chooseObjects(ctx context.Context, conns map[string]gateway.Connection, gw *gateway.Client, dataDir string, log *slog.Logger) objstore.Store {
	disk := objstore.Disk{Root: filepath.Join(dataDir, "objects")}
	if _, ok := conns["tigris"]; !ok {
		return disk
	}
	bucket, err := objstore.BucketName(filepath.Join(dataDir, "tigris_bucket"))
	if err != nil {
		log.Warn("tigris: no bucket name, keeping objects on disk", "err", err)
		return disk
	}
	t := &objstore.Tigris{GW: gw, Bucket: bucket}
	if err := t.EnsureBucket(ctx); err != nil {
		log.Warn("tigris: bucket not ready, keeping objects on disk", "bucket", bucket, "err", err)
		return disk
	}
	log.Info("objects in Tigris", "bucket", bucket)
	return t
}

// chooseDecider picks Jev when its connector reaches this Sprite, and the
// LLM decider with the Claude credential otherwise. With neither, sources
// are not looked for.
func chooseDecider(conns map[string]gateway.Connection, gw *gateway.Client, tokenFile, keyFile string, live *options.Live, log *slog.Logger) decide.Decider {
	if _, ok := conns["typesafe"]; ok {
		log.Info("decisions by Jev")
		return &decide.Jev{GW: gw, ModelOf: func() string { return live.Get().JevModel }}
	}
	if tokenFile != "" || keyFile != "" {
		log.Info("decisions by the LLM fallback", "model", readerModel)
		return &decide.LLM{Runner: claude.Runner{TokenFile: tokenFile, KeyFile: keyFile, Model: readerModel,
			ModelOf: func() string { return live.Get().ReaderModel }}}
	}
	log.Warn("no decider: connect TypeSafeAI or provide a Claude credential; sources are not looked for")
	return nil
}

// deciderName names what decides on changes, for the agent's page: empty with
// no decider.
func deciderName(d decide.Decider) string {
	if d == nil {
		return ""
	}
	return d.Name()
}

// linkFly links a workspace to its Fly.io app: the one a fly.toml in the
// repo names, else an app in the user's org named like the repo.
func linkFly(ctx context.Context, st *store.Store, fc *fly.Client, ws model.Workspace, snapshot, localRepos string, log *slog.Logger) {
	dir := snapshot
	if localRepos != "" {
		dir = filepath.Join(localRepos, ws.Repo)
	}
	if cfgs := fly.FindConfigs(os.DirFS(dir)); len(cfgs) > 0 {
		if _, err := st.SetFlyApp(ctx, ws.ID, cfgs[0].App, cfgs[0].Path, "fly.toml"); err == nil {
			log.Info("linked to Fly.io", "repo", ws.FullName(), "app", cfgs[0].App, "from", cfgs[0].Path)
		}
		return
	}
	if !fc.Ready() {
		return
	}
	org, _ := st.Setting(ctx, "fly_org")
	if org == "" {
		org = "personal"
	}
	apps, err := fc.Apps(ctx, org)
	if err != nil {
		return
	}
	want := fly.Name(ws.Repo)
	for _, a := range apps {
		if a.Name == want {
			if _, err := st.SetFlyApp(ctx, ws.ID, a.Name, "", "name"); err == nil {
				log.Info("linked to Fly.io", "repo", ws.FullName(), "app", a.Name, "by", "name")
			}
			return
		}
	}
}

// spriteName is this Sprite's name, the prefix its connectors are granted
// to: a Sprite's hostname is its name. Elsewhere it is the usual name.
func spriteName() string {
	if h, err := os.Hostname(); err == nil && h != "" && !strings.Contains(h, ".") {
		return h
	}
	return mainSprite
}

// connectionsKey keeps the latest check of the connections in the settings.
const connectionsKey = "connections_check"

// connectorNames are the services Omnidelta uses that a Sprites connector
// reaches from this Sprite, by the names its pages use.
func connectorNames(conns map[string]gateway.Connection) []string {
	var out []string
	for _, c := range []struct{ provider, name string }{
		{"github", "GitHub"}, {"typesafe", "Jev"}, {"pinecone", "Pinecone"}, {"tigris", "Tigris"}, {"exa", "Exa"},
		{"slack", "Slack"}, {"agentmail", "AgentMail"},
	} {
		if _, ok := conns[c.provider]; ok {
			out = append(out, c.name)
		}
	}
	return out
}

// onSprite is the name of the Sprite Omnidelta runs on, for the agent's
// page; empty anywhere else.
func onSprite() string {
	if _, err := os.Stat("/.sprite"); err != nil {
		return ""
	}
	return spriteName()
}

// claudeCredential picks the install's one Claude credential: the
// subscription token or the Console API key, whichever file holds one.
// Both is refused: an API key in the environment outranks the token, so
// an install uses exactly one.
func claudeCredential(tokenFile, keyFile string) (token, key string, err error) {
	t, k := hasToken(tokenFile), hasToken(keyFile)
	switch {
	case t && k:
		return "", "", fmt.Errorf("both %s and %s hold a credential: keep exactly one", tokenFile, keyFile)
	case t:
		return tokenFile, "", nil
	case k:
		return "", keyFile, nil
	}
	return "", "", nil
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	secrets := fs.String("secrets", "/home/sprite/omnidelta/secrets", "directory holding the Claude credential (claude_token or anthropic_api_key) and sprites_token")
	fs.Parse(args)
	tokenFile, keyFile, credErr := claudeCredential(filepath.Join(*secrets, "claude_token"), filepath.Join(*secrets, "anthropic_api_key"))
	if credErr != nil {
		return credErr
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	results := doctor.Run(ctx, doctor.Config{
		Gateway:          gateway.New(),
		Claude:           claude.Runner{TokenFile: tokenFile, KeyFile: keyFile, Model: readerModel},
		SpritesTokenFile: filepath.Join(*secrets, "sprites_token"),
		SpritesAPI:       spritesAPI,
		MainSprite:       spriteName(),
		HTTP:             &http.Client{Timeout: 30 * time.Second},
	})

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, r := range results {
		need := "optional"
		if r.Required {
			need = "required"
		}
		detail := r.Detail
		if r.Status == doctor.Missing && r.Fallback != "" {
			detail += " Without it: " + r.Fallback
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.Status, r.Name, need, detail)
	}
	tw.Flush()
	if n := doctor.Failed(results); n > 0 {
		return fmt.Errorf("%d check(s) failed", n)
	}
	return nil
}

// checkedKey is where the time sources were last read on schedule is kept,
// so a restart or a waker between checks does not read them early.
const checkedKey = "agent.checked_at"

// checkDue reports whether a period has passed since sources were last read
// on schedule.
func checkDue(ctx context.Context, st *store.Store, every time.Duration) bool {
	v, err := st.Setting(ctx, checkedKey)
	if err != nil || v == "" {
		return true
	}
	at, err := time.Parse(time.RFC3339, v)
	return err != nil || time.Since(at) >= every-time.Minute
}
