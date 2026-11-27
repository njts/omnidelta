// Package live publishes the public page: a read-only view of the agent at
// work on the apps you chose, served by a Sprite of its own. That Sprite
// holds no credentials and reaches no connector; the agent's Sprite writes
// the page's data to it after its work, and it serves only that.
package live

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/api"
	sprites "github.com/superfly/sprites-go"
)

// Dir is where the public page's data lives on its Sprite.
const Dir = "/home/sprite/live"

// Sprites is what the publisher needs of the Sprites API.
type Sprites interface {
	// Write puts data at path on the named Sprite.
	Write(ctx context.Context, sprite, path string, data []byte) error
	// Info gives the Sprite's URL, and whether it opens without signing in.
	Info(ctx context.Context, sprite string) (url string, public bool, err error)
	SetPublic(ctx context.Context, sprite string, public bool) error
}

// Publisher pushes the public page's data to its Sprite: soon after it is
// asked to, and every few minutes while the agent is awake.
type Publisher struct {
	Snapshot func(ctx context.Context) ([]byte, error)           // the page's data, as GET /api/live answers it
	Settings func(ctx context.Context) (api.LiveSettings, error) // which apps, and which Sprite
	Sprites  Sprites
	Main     string // the agent's own Sprite: connectors are granted by its name as a prefix
	Every    time.Duration
	Log      *slog.Logger

	mu    sync.Mutex
	state api.LiveState
	kick  chan struct{}
	once  sync.Once
}

func (p *Publisher) init() { p.once.Do(func() { p.kick = make(chan struct{}, 1) }) }

// Kick pushes the page soon.
func (p *Publisher) Kick() {
	p.init()
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

// State is how the last push went.
func (p *Publisher) State() api.LiveState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

// Run pushes the page now, every p.Every, and when kicked, until ctx ends.
func (p *Publisher) Run(ctx context.Context) {
	p.init()
	every := p.Every
	if every <= 0 {
		every = 2 * time.Minute
	}
	t := time.NewTicker(every)
	defer t.Stop()
	p.push(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-p.kick:
			// A burst of changes makes one push.
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
		p.push(ctx)
	}
}

func (p *Publisher) push(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := p.Push(ctx); err != nil && p.Log != nil {
		p.Log.Warn("public page: push", "err", err)
	}
}

// ErrOff means no app or no Sprite is chosen: nothing is published.
var ErrOff = errors.New("the public page is off")

// Push writes the page's data to its Sprite now.
func (p *Publisher) Push(ctx context.Context) error {
	set, err := p.Settings(ctx)
	if err != nil {
		return p.fail(fmt.Errorf("read the settings: %w", err))
	}
	if len(set.Apps) == 0 || set.Sprite == "" {
		p.mu.Lock()
		p.state = api.LiveState{}
		p.mu.Unlock()
		return ErrOff
	}
	if err := api.PublicSpriteName(set.Sprite, api.MainSprite(p.Main)); err != nil {
		return p.fail(err)
	}
	data, err := p.Snapshot(ctx)
	if err != nil {
		return p.fail(fmt.Errorf("make the page: %w", err))
	}
	if err := p.Sprites.Write(ctx, set.Sprite, Dir+"/live.json", data); err != nil {
		return p.fail(fmt.Errorf("write to %s: %w", set.Sprite, err))
	}
	url, public, err := p.Sprites.Info(ctx, set.Sprite)
	if err != nil {
		return p.fail(fmt.Errorf("read %s: %w", set.Sprite, err))
	}
	p.mu.Lock()
	p.state = api.LiveState{PushedAt: time.Now().UTC().Format(time.RFC3339), URL: url, Public: public}
	p.mu.Unlock()
	return nil
}

// SetPublic opens the page's Sprite to anyone, or closes it to your organization.
func (p *Publisher) SetPublic(ctx context.Context, public bool) error {
	set, err := p.Settings(ctx)
	if err != nil {
		return err
	}
	if set.Sprite == "" {
		return errors.New("choose the Sprite that serves the public page first")
	}
	if err := api.PublicSpriteName(set.Sprite, api.MainSprite(p.Main)); err != nil {
		return err
	}
	if err := p.Sprites.SetPublic(ctx, set.Sprite, public); err != nil {
		return err
	}
	p.mu.Lock()
	p.state.Public = public
	p.mu.Unlock()
	p.Kick()
	return nil
}

func (p *Publisher) fail(err error) error {
	p.mu.Lock()
	p.state.Problem = err.Error()
	p.mu.Unlock()
	return err
}

// API is the Sprites API, as the publisher uses it.
type API struct {
	Client *sprites.Client
}

func (a API) Write(ctx context.Context, sprite, path string, data []byte) error {
	sp, err := a.Client.GetSprite(ctx, sprite)
	if err != nil {
		return err
	}
	dir := path[:strings.LastIndex(path, "/")]
	// Written whole, then moved into place, so a reader never sees half a page.
	cmd := sp.CommandContext(ctx, "sh", "-c", `mkdir -p "$1" && cat > "$2.tmp" && mv "$2.tmp" "$2"`, "sh", dir, path)
	cmd.Stdin = bytes.NewReader(data)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(out.String()))
	}
	return nil
}

func (a API) Info(ctx context.Context, sprite string) (string, bool, error) {
	sp, err := a.Client.GetSprite(ctx, sprite)
	if err != nil {
		return "", false, err
	}
	return sp.URL, sp.URLSettings != nil && sp.URLSettings.Auth == "public", nil
}

func (a API) SetPublic(ctx context.Context, sprite string, public bool) error {
	auth := "sprite"
	if public {
		auth = "public"
	}
	return a.Client.UpdateURLSettings(ctx, sprite, &sprites.URLSettings{Auth: auth})
}
