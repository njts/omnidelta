package workers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/fly"
)

// Deployer deploys apps to Fly.io from deploy workers.
//
// A deploy worker runs only flyctl, a pinned release checked against its
// published checksum, and never the repo's code: the image is built on
// Fly's remote builders. Its network is open, because those builders are
// reached at addresses the API hands out, which an allowlist of names
// cannot cover. It holds only the Fly.io token, given over stdin to each
// command that needs it, and it is deleted when the deploy ends.
type Deployer struct {
	Factory   Factory
	TokenFile string
}

// DeployRequest says what to deploy where.
type DeployRequest struct {
	ID     string // names the worker
	Dir    string // the repo's files, as they should run
	App    string
	Config string // the repo's fly.toml; empty to use the app's current configuration
	Org    string // when set, the app is created in this org first
}

// DeployResult is a finished deploy.
type DeployResult struct {
	URL     string // where the app answers
	Output  string // the end of flyctl's output
	Created bool   // the app was created, even if the deploy then failed
}

const flyctlPath = "/home/sprite/bin/flyctl"

var visitRE = regexp.MustCompile(`https://[a-z0-9.-]+\.fly\.dev/?`)

// Deploy builds the repo at req.Dir and releases it as req.App. progress
// hears each step.
func (d *Deployer) Deploy(ctx context.Context, req DeployRequest, progress func(string)) (DeployResult, error) {
	if !fly.ValidName(req.App) || req.Org != "" && !fly.ValidName(req.Org) || !fly.ValidConfig(req.Config) {
		return DeployResult{}, fmt.Errorf("deploy: %q, %q or %q is not a valid app, org or config name", req.App, req.Org, req.Config)
	}
	raw, err := os.ReadFile(d.TokenFile)
	if err != nil {
		return DeployResult{}, fly.ErrNoToken
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return DeployResult{}, fly.ErrNoToken
	}
	repo, err := tarDir(req.Dir, maxRepo)
	if err != nil {
		return DeployResult{}, err
	}

	progress("Starting a deploy worker")
	m, err := d.Factory.New(ctx, workerName("od-deploy", req.ID), nil)
	if err != nil {
		return DeployResult{}, err
	}
	defer m.Delete(context.WithoutCancel(ctx))

	progress("Installing flyctl " + fly.Flyctl.Version)
	install := fmt.Sprintf("set -e; curl -fsSL --retry 3 -o /tmp/flyctl.tgz %s; echo '%s  /tmp/flyctl.tgz' | sha256sum -c - >/dev/null; mkdir -p /home/sprite/bin; tar -xzf /tmp/flyctl.tgz -C /home/sprite/bin flyctl",
		fly.Flyctl.URL, fly.Flyctl.SHA256)
	if err := must(m.Run(ctx, BaseEnv, "", nil, "bash", "-c", install)); err != nil {
		return DeployResult{}, fmt.Errorf("install flyctl: %w", err)
	}
	if err := must(m.Run(ctx, BaseEnv, "", bytes.NewReader(repo), "bash", "-c", "mkdir -p "+RepoDir+" && tar -xzf - -C "+RepoDir)); err != nil {
		return DeployResult{}, fmt.Errorf("copy the repo: %w", err)
	}

	// flyctl reads the token from stdin, so it never appears in a command
	// line, an environment file or a log.
	withToken := func(ctx context.Context, step string, args ...string) (Output, error) {
		progress(step)
		script := `read -r FLY_API_TOKEN; export FLY_API_TOKEN; exec ` + flyctlPath + ` "$@"`
		return m.Run(ctx, BaseEnv, RepoDir, strings.NewReader(token+"\n"), "bash", append([]string{"-c", script, "flyctl"}, args...)...)
	}
	var res DeployResult
	if req.Org != "" {
		out, err := withToken(ctx, "Creating the Fly.io app "+req.App, "apps", "create", req.App, "--org", req.Org)
		if err := flyErr(out, err); err != nil {
			return res, fmt.Errorf("create the app: %w", err)
		}
		res.Created = true
	}
	config := req.Config
	if config == "" {
		// An app deployed by hand often has no fly.toml in its repo: its
		// current configuration is fetched instead.
		out, err := withToken(ctx, "Reading the app's configuration from Fly.io", "config", "save", "-a", req.App, "-y")
		if err := flyErr(out, err); err != nil {
			return res, fmt.Errorf("read the app's configuration: %w", err)
		}
		config = "fly.toml"
	}
	dctx, cancel := context.WithTimeout(ctx, 25*time.Minute)
	defer cancel()
	out, err := withToken(dctx, "Building on Fly.io and releasing", "deploy", "--remote-only", "--yes", "-a", req.App, "--config", config)
	res.Output = lastLines(string(out.Stdout)+string(out.Stderr), 30)
	if err := flyErr(out, err); err != nil {
		return res, fmt.Errorf("deploy: %w", err)
	}
	res.URL = "https://" + req.App + ".fly.dev"
	if u := visitRE.FindString(string(out.Stdout)); u != "" {
		res.URL = strings.TrimSuffix(u, "/")
	}
	return res, nil
}

// flyErr turns a failed flyctl run into an error with its last words.
func flyErr(out Output, err error) error {
	if err != nil {
		return err
	}
	if out.Code == 0 {
		return nil
	}
	text := strings.TrimSpace(string(out.Stderr))
	if text == "" {
		text = strings.TrimSpace(string(out.Stdout))
	}
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "Error:") {
			return errors.New(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "Error:")))
		}
	}
	return fmt.Errorf("flyctl exited %d: %s", out.Code, lastLines(text, 3))
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
