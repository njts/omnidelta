package workers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeployRunsOnlyCheckedFlyctlWithTheTokenOnStdin(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM nginx\n"), 0o644)
	tokenFile := filepath.Join(t.TempDir(), "fly_token")
	os.WriteFile(tokenFile, []byte("FlyV1 fm2_secret\n"), 0o600)
	m := &fakeMachine{answer: func(cmd string) Output {
		if strings.Contains(cmd, " deploy ") {
			return Output{Stdout: []byte("Visit your newly deployed app at https://logo-api.fly.dev/\n")}
		}
		return Output{}
	}}
	f := &fakeFactory{m: m}
	d := &Deployer{Factory: f, TokenFile: tokenFile}
	var steps []string
	res, err := d.Deploy(context.Background(), DeployRequest{ID: "7", Dir: dir, App: "logo-api", Org: "personal"}, func(s string) { steps = append(steps, s) })
	if err != nil {
		t.Fatal(err)
	}
	if res.URL != "https://logo-api.fly.dev" {
		t.Errorf("url = %q", res.URL)
	}
	if len(f.allow) != 1 || f.allow[0] != nil || !strings.HasPrefix(f.names[0], "od-deploy-7-") {
		t.Errorf("worker %v with network %v", f.names, f.allow)
	}
	joined := strings.Join(m.cmds, "\n")
	for _, want := range []string{"sha256sum -c", "apps create logo-api --org personal", "config save -a logo-api", "deploy --remote-only --yes -a logo-api --config fly.toml"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no %q in:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "fm2_secret") {
		t.Error("the token is in a command line")
	}
	for _, env := range m.envs {
		if strings.Contains(strings.Join(env, " "), "fm2_secret") {
			t.Error("the token is in an environment")
		}
	}
	given := 0
	for _, in := range m.stdins {
		if in == "FlyV1 fm2_secret\n" {
			given++
		}
	}
	if given != 3 {
		t.Errorf("token given over stdin %d times, want 3 (create, config, deploy)", given)
	}
	if m.deleted != 1 || len(steps) < 4 {
		t.Errorf("deleted %d, steps %v", m.deleted, steps)
	}
}

func TestDeployRefusesNamesThatAreNotNames(t *testing.T) {
	d := &Deployer{Factory: &fakeFactory{m: &fakeMachine{}}, TokenFile: "/nonexistent"}
	for _, req := range []DeployRequest{
		{App: "x; rm -rf /"}, {App: "ok-app", Org: "$(id)"}, {App: "ok-app", Config: "../../etc/passwd"},
	} {
		if _, err := d.Deploy(context.Background(), req, func(string) {}); err == nil || !strings.Contains(err.Error(), "not a valid") {
			t.Errorf("%+v: err = %v", req, err)
		}
	}
}
