package live

import (
	"context"
	"errors"
	"testing"

	"github.com/njts/omnidelta/internal/api"
)

type fakeSprites struct {
	wrote  map[string][]byte // "sprite:path"
	public map[string]bool
}

func (f *fakeSprites) Write(_ context.Context, sprite, path string, data []byte) error {
	f.wrote[sprite+":"+path] = data
	return nil
}

func (f *fakeSprites) Info(_ context.Context, sprite string) (string, bool, error) {
	return "https://" + sprite + ".sprites.app", f.public[sprite], nil
}

func (f *fakeSprites) SetPublic(_ context.Context, sprite string, public bool) error {
	f.public[sprite] = public
	return nil
}

func publisher(set api.LiveSettings) (*Publisher, *fakeSprites) {
	sp := &fakeSprites{wrote: map[string][]byte{}, public: map[string]bool{}}
	return &Publisher{
		Snapshot: func(context.Context) ([]byte, error) { return []byte(`{"apps":[]}`), nil },
		Settings: func(context.Context) (api.LiveSettings, error) { return set, nil },
		Sprites:  sp,
		Main:     "omnidelta-main",
	}, sp
}

func TestPushWritesThePageToItsSprite(t *testing.T) {
	p, sp := publisher(api.LiveSettings{Apps: []string{"acme/shop"}, Sprite: "omnidelta-live"})
	if err := p.Push(context.Background()); err != nil {
		t.Fatal(err)
	}
	if string(sp.wrote["omnidelta-live:"+Dir+"/live.json"]) != `{"apps":[]}` {
		t.Errorf("wrote %v", sp.wrote)
	}
	if st := p.State(); st.PushedAt == "" || st.URL == "" || st.Public || st.Problem != "" {
		t.Errorf("state = %+v", st)
	}
	if err := p.SetPublic(context.Background(), true); err != nil || !sp.public["omnidelta-live"] || !p.State().Public {
		t.Errorf("SetPublic: %v, %v, %+v", err, sp.public, p.State())
	}
}

func TestPushRefusesASpriteThatWouldGetTheConnectors(t *testing.T) {
	p, sp := publisher(api.LiveSettings{Apps: []string{"acme/shop"}, Sprite: "omnidelta-main-live"})
	if err := p.Push(context.Background()); !errors.Is(err, api.ErrSpriteName) {
		t.Errorf("push = %v, want ErrSpriteName", err)
	}
	if len(sp.wrote) != 0 || p.State().Problem == "" {
		t.Errorf("wrote %v, state %+v", sp.wrote, p.State())
	}
	if err := p.SetPublic(context.Background(), true); err == nil || sp.public["omnidelta-main-live"] {
		t.Error("made a Sprite with the connectors' prefix public")
	}
}

func TestNothingIsPublishedWithoutAppsOrASprite(t *testing.T) {
	for _, set := range []api.LiveSettings{{Sprite: "omnidelta-live"}, {Apps: []string{"acme/shop"}}} {
		p, sp := publisher(set)
		if err := p.Push(context.Background()); !errors.Is(err, ErrOff) || len(sp.wrote) != 0 {
			t.Errorf("%+v: push = %v, wrote %v", set, err, sp.wrote)
		}
	}
}
