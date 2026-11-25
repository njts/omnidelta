package fly

import (
	"testing"
	"testing/fstest"
)

func TestFindConfigs(t *testing.T) {
	fsys := fstest.MapFS{
		"fly.toml":                {Data: []byte("# fly.toml app configuration\napp = \"logo-api\"\nprimary_region = \"iad\"\n")},
		"worker/fly.toml":         {Data: []byte("app = 'logo-worker'\n")},
		"docs/fly.toml":           {Data: []byte("[build]\napp = \"not-top-level\"\n")},
		"node_modules/x/fly.toml": {Data: []byte("app = \"ignored\"\n")},
	}
	got := FindConfigs(fsys)
	if len(got) != 2 || got[0] != (Config{"fly.toml", "logo-api"}) || got[1] != (Config{"worker/fly.toml", "logo-worker"}) {
		t.Errorf("configs = %+v", got)
	}
}

func TestNames(t *testing.T) {
	for repo, want := range map[string]string{"Logo-API": "logo-api", "www.unifraction.io": "www-unifraction-io", "402": "402", "_x_": "app-x", "My  App!": "my-app"} {
		if got := Name(repo); got != want || !ValidName(got) {
			t.Errorf("Name(%q) = %q, want %q", repo, got, want)
		}
	}
	for _, bad := range []string{"", "-x", "x-", "UPPER", "a b", "a;b", "$(id)"} {
		if ValidName(bad) {
			t.Errorf("%q is valid", bad)
		}
	}
	if !ValidConfig("api/fly.toml") || ValidConfig("../fly.toml") || ValidConfig("/etc/fly.toml") || ValidConfig("a b") {
		t.Error("ValidConfig")
	}
	if Auth("FlyV1 fm2_x") != "FlyV1 fm2_x" || Auth("abc") != "Bearer abc" {
		t.Error("Auth")
	}
}
