// Package workers runs code changes and tests on throwaway worker Sprites,
// never on the main Sprite.
//
//   - The fix worker gets the repo's files and the Claude token, passed with
//     the one command that needs it and never written to disk. Its network
//     reaches Anthropic only. Claude Code edits files there, with no shell
//     and nothing loaded from the repo's settings, and the worker returns
//     the changed files.
//   - The test worker gets the repo's files and no secrets at all. Its
//     network reaches package registries only. It runs the repo's tests
//     before and after the change.
//   - The deploy worker gets the repo's files and the Fly.io token, over
//     stdin to each command. It runs only a pinned, checked flyctl, which
//     builds on Fly's builders; see Deployer for why its network is open.
//
// Each worker is deleted when its run ends, however it ends.
package workers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	sprites "github.com/superfly/sprites-go"
)

// Machine is a worker Sprite.
type Machine interface {
	// Run runs a command and returns its output and exit code. A command
	// that runs and exits non-zero is not an error.
	Run(ctx context.Context, env []string, dir string, stdin io.Reader, name string, args ...string) (Output, error)
	Delete(ctx context.Context) error
}

// Output is what a command printed and how it ended.
type Output struct {
	Stdout, Stderr []byte
	Code           int
}

// Factory makes worker Sprites whose network reaches only allow; a nil
// allow leaves the network open, for deploy workers only.
type Factory interface {
	New(ctx context.Context, name string, allow []string) (Machine, error)
}

// BaseEnv is a Sprite's own environment. Commands get it, plus what they
// alone need.
var BaseEnv = []string{
	"PATH=/home/sprite/.local/bin:/.sprite/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	"HOME=/home/sprite",
	"LANG=en_US.UTF-8",
}

// RepoDir is where the repo's files go on a worker.
const RepoDir = "/home/sprite/repo"

// Sprites makes workers with the Sprites API.
type Sprites struct {
	Client *sprites.Client
}

func (s *Sprites) New(ctx context.Context, name string, allow []string) (Machine, error) {
	return s.NewPrepared(ctx, name, allow, nil)
}

// Preparer is a Factory that can set a worker up before its network is
// limited: the setup may need to download, and the worker holds nothing yet.
type Preparer interface {
	NewPrepared(ctx context.Context, name string, allow []string, setup func(Machine) error) (Machine, error)
}

// NewPrepared makes a worker, runs setup on it while its network is still
// open, then limits the network to allow. A worker whose setup fails is
// deleted.
func (s *Sprites) NewPrepared(ctx context.Context, name string, allow []string, setup func(Machine) error) (Machine, error) {
	sp, err := s.create(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("create worker %s: %w", name, err)
	}
	m := &spriteMachine{s: sp, client: s.Client, name: name}
	if setup != nil {
		if err := setup(m); err != nil {
			m.Delete(context.WithoutCancel(ctx))
			return nil, fmt.Errorf("prepare worker %s: %w", name, err)
		}
	}
	if allow == nil {
		return m, nil // a deploy worker: see Deployer
	}
	rules := make([]sprites.NetworkPolicyRule, 0, len(allow))
	for _, d := range allow {
		rules = append(rules, sprites.NetworkPolicyRule{Action: "allow", Domain: d})
	}
	if err := sp.UpdateNetworkPolicy(ctx, &sprites.NetworkPolicy{Rules: rules}); err != nil {
		m.Delete(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("limit worker %s's network: %w", name, err)
	}
	return m, nil
}

// createTries is how many times a worker's creation is tried: a dropped
// connection or a busy API should not cost a whole run.
const createTries = 3

// createPause is the wait before the second try; each later one waits longer.
var createPause = 3 * time.Second

// create makes a worker Sprite, trying again after a failure that may pass.
// A Sprite whose creation answer was lost is used as it is.
func (s *Sprites) create(ctx context.Context, name string) (*sprites.Sprite, error) {
	for try := 1; ; try++ {
		sp, err := s.Client.CreateSprite(ctx, name, nil)
		if err == nil {
			return sp, nil
		}
		if try == createTries || !passing(err) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(time.Duration(try) * createPause):
		}
		if got, gerr := s.Client.GetSprite(ctx, name); gerr == nil {
			return got, nil
		}
	}
}

// passing reports whether a failed call may work when tried again: the
// connection failed or timed out, or the API was busy (429) or failed
// on its side (5xx).
func passing(err error) bool {
	var ne net.Error
	var api *sprites.APIError
	switch {
	case errors.As(err, &api):
		return api.StatusCode == http.StatusTooManyRequests || api.StatusCode >= 500
	case errors.As(err, &ne):
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "(status 429)") || strings.Contains(msg, "(status 5")
}

type spriteMachine struct {
	s      *sprites.Sprite
	client *sprites.Client
	name   string
}

// maxOutput caps what is kept of a command's output.
const maxOutput = 8 << 20

func (m *spriteMachine) Run(ctx context.Context, env []string, dir string, stdin io.Reader, name string, args ...string) (Output, error) {
	cmd := m.s.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdin = stdin
	var out, errb capped
	out.max, errb.max = maxOutput, maxOutput
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	o := Output{Stdout: out.b.Bytes(), Stderr: errb.b.Bytes(), Code: cmd.ExitCode()}
	var exit *sprites.ExitError
	if err != nil && !errors.As(err, &exit) {
		return o, fmt.Errorf("%s on %s: %w", name, m.name, err)
	}
	return o, nil
}

func (m *spriteMachine) Delete(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return m.client.DeleteSprite(ctx, m.name)
}

// capped keeps the first max bytes written to it.
type capped struct {
	b   bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.b.Len(); room > 0 {
		c.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// tarDir packs a repo's files as a gzipped tarball, without version control,
// installed packages or build output. A repo whose files pack to more than
// limit does not fit a worker's input.
func tarDir(dir string, limit int) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	root := os.DirFS(dir)
	err := fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", ".next", "target":
				if p != "." {
					return fs.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > 16<<20 {
			return nil // a file this large is data, not code
		}
		b, err := fs.ReadFile(root, p)
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: p, Mode: int64(info.Mode().Perm()), Size: int64(len(b)), ModTime: info.ModTime()}); err != nil {
			return err
		}
		if _, err := tw.Write(b); err != nil {
			return err
		}
		if buf.Len() > limit {
			return fmt.Errorf("the repo's files are larger than a worker takes (%d MB)", limit>>20)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// tarFiles packs the given files as a gzipped tarball.
func tarFiles(files map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, b := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(b))}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(b); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// untarFiles reads a gzipped tarball of files from a worker. Only regular
// files with paths inside the repo are taken.
func untarFiles(b []byte, maxTotal int) (map[string][]byte, error) {
	out := map[string][]byte{}
	if len(b) == 0 {
		return out, nil
	}
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	total := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(h.Name, "./")
		if h.Typeflag != tar.TypeReg || !localName(name) {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, int64(maxTotal-total+1)))
		if err != nil {
			return nil, err
		}
		total += len(data)
		if total > maxTotal {
			return nil, errors.New("the changed files are larger than a pull request takes")
		}
		out[name] = data
	}
}

// localName reports whether name is a clean path inside the repo, as the
// files a worker reports changed or deleted must be.
func localName(name string) bool {
	return filepath.IsLocal(name) && path.Clean(name) == name && !strings.Contains(name, `\`)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
