package workspace

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type entry struct {
	name string
	typ  byte
	body string
	link string
}

func tarball(t *testing.T, commit string, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if commit != "" {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header",
			PAXRecords: map[string]string{"comment": commit}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: 0o644, Linkname: e.link}
		if e.typ == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if e.typ == tar.TypeDir {
			h.Mode = 0o755
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			io.WriteString(tw, e.body)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.Type()&os.ModeSymlink != 0 {
			out[filepath.ToSlash(rel)] = "SYMLINK"
			return nil
		}
		b, _ := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return out
}

func TestExtractWritesFilesAndDropsTheTopFolder(t *testing.T) {
	data := tarball(t, "4897093abc",
		entry{name: "o-r-4897093/", typ: tar.TypeDir},
		entry{name: "o-r-4897093/README.md", typ: tar.TypeReg, body: "hi"},
		entry{name: "o-r-4897093/api/requirements.txt", typ: tar.TypeReg, body: "flask==2.2.2\n"},
		entry{name: "o-r-4897093/link", typ: tar.TypeSymlink, link: "/etc/passwd"},
		entry{name: "o-r-4897093/hard", typ: tar.TypeLink, link: "o-r-4897093/README.md"},
		entry{name: "o-r-4897093/dev", typ: tar.TypeChar},
		// A file "through" the skipped symlink lands inside the folder.
		entry{name: "o-r-4897093/link/shadow", typ: tar.TypeReg, body: "inside"},
	)
	dir := t.TempDir()
	st, err := Extract(bytes.NewReader(data), dir, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if st.Commit != "4897093abc" || st.Files != 3 || st.Skipped != 3 {
		t.Errorf("stats = %+v", st)
	}
	got := files(t, dir)
	want := map[string]string{"README.md": "hi", "api/requirements.txt": "flask==2.2.2\n", "link/shadow": "inside"}
	if len(got) != len(want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestExtractRejectsPathsOutsideTheFolder(t *testing.T) {
	for _, name := range []string{
		"o-r-1/../../evil",
		"o-r-1/a/../../../evil",
		"/etc/cron.d/evil",
		`o-r-1/..\..\evil`,
		"o-r-1/./a",
	} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "repo")
			os.Mkdir(dir, 0o755)
			_, err := Extract(bytes.NewReader(tarball(t, "", entry{name: name, typ: tar.TypeReg, body: "x"})), dir, DefaultLimits)
			if err == nil {
				t.Fatal("extracted")
			}
			if got := files(t, parent); len(got) != 0 {
				t.Fatalf("wrote %v", got)
			}
		})
	}
}

func TestExtractLimits(t *testing.T) {
	big := strings.Repeat("x", 2048)
	data := tarball(t, "",
		entry{name: "top/a", typ: tar.TypeReg, body: "small"},
		entry{name: "top/b", typ: tar.TypeReg, body: big},
		entry{name: "top/c", typ: tar.TypeReg, body: "small"},
	)
	dir := t.TempDir()
	st, err := Extract(bytes.NewReader(data), dir, Limits{MaxDownload: 1 << 20, MaxTotal: 1 << 20, MaxFile: 1024, MaxFiles: 10})
	if err != nil || st.Files != 2 || st.Skipped != 1 {
		t.Errorf("a file over MaxFile: stats %+v, err %v", st, err)
	}
	for name, lim := range map[string]Limits{
		"MaxFiles":    {MaxDownload: 1 << 20, MaxTotal: 1 << 20, MaxFile: 4096, MaxFiles: 2},
		"MaxTotal":    {MaxDownload: 1 << 20, MaxTotal: 1024, MaxFile: 4096, MaxFiles: 10},
		"MaxDownload": {MaxDownload: 64, MaxTotal: 1 << 20, MaxFile: 4096, MaxFiles: 10},
	} {
		if _, err := Extract(bytes.NewReader(data), t.TempDir(), lim); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: err = %v, want ErrTooLarge", name, err)
		}
	}
	if _, err := Extract(strings.NewReader("not gzip"), t.TempDir(), DefaultLimits); err == nil {
		t.Error("a body that is not a tarball was accepted")
	}
}

type fakeAPI struct {
	sha      string
	tarballs int
	body     []byte
	err      error
}

func (f *fakeAPI) HeadSHA(context.Context, string, string) (string, error) { return f.sha, f.err }

func (f *fakeAPI) Tarball(context.Context, string, string, string) (io.ReadCloser, error) {
	f.tarballs++
	return io.NopCloser(bytes.NewReader(f.body)), nil
}

func TestGitHubFetchCachesAndPrunes(t *testing.T) {
	const sha1 = "1111111111111111111111111111111111111111"
	const sha2 = "2222222222222222222222222222222222222222"
	api := &fakeAPI{sha: sha1, body: tarball(t, sha1, entry{name: "O-R-1111111/go.mod", typ: tar.TypeReg, body: "module x\n"})}
	g := &GitHub{API: api, Root: t.TempDir(), Limits: DefaultLimits}
	ctx := context.Background()

	snap, err := g.Fetch(ctx, "O", "R")
	if err != nil {
		t.Fatal(err)
	}
	if snap.SHA != sha1 || snap.Dir != filepath.Join(g.Root, "o", "r", sha1) {
		t.Errorf("snapshot = %+v", snap)
	}
	if b, _ := os.ReadFile(filepath.Join(snap.Dir, "go.mod")); string(b) != "module x\n" {
		t.Errorf("go.mod = %q", b)
	}
	if _, err := g.Fetch(ctx, "o", "r"); err != nil || api.tarballs != 1 {
		t.Errorf("second fetch of the same commit downloaded again: %d downloads, err %v", api.tarballs, err)
	}

	api.sha = sha2
	snap2, err := g.Fetch(ctx, "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(snap.Dir); !os.IsNotExist(err) {
		t.Error("the older snapshot was kept")
	}
	if entries, _ := os.ReadDir(filepath.Dir(snap2.Dir)); len(entries) != 1 {
		t.Errorf("repo folder holds %d entries, want 1", len(entries))
	}

	api.sha = "../../etc"
	if _, err := g.Fetch(ctx, "o", "r"); err == nil {
		t.Error("a malformed commit id was used as a folder name")
	}
	api.err = errors.New("GitHub is down")
	if _, err := g.Fetch(ctx, "o", "r"); err == nil {
		t.Error("an API error was swallowed")
	}
}

func TestDirFetchReadsTheCheckedOutCommit(t *testing.T) {
	const sha = "4897093aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	root := t.TempDir()
	repo := filepath.Join(root, "omnidelta-demo")
	os.MkdirAll(filepath.Join(repo, ".git", "refs", "heads"), 0o755)
	os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	os.WriteFile(filepath.Join(repo, ".git", "refs", "heads", "main"), []byte(sha+"\n"), 0o644)

	snap, err := Dir{Root: root}.Fetch(context.Background(), "njts", "omnidelta-demo")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Dir != repo || snap.SHA != sha {
		t.Errorf("snapshot = %+v", snap)
	}

	// A packed ref works too.
	os.Remove(filepath.Join(repo, ".git", "refs", "heads", "main"))
	os.WriteFile(filepath.Join(repo, ".git", "packed-refs"), []byte("# pack-refs\n"+sha+" refs/heads/main\n"), 0o644)
	if snap, _ := (Dir{Root: root}).Fetch(context.Background(), "njts", "omnidelta-demo"); snap.SHA != sha {
		t.Errorf("packed ref: sha = %q", snap.SHA)
	}
	if _, err := (Dir{Root: root}).Fetch(context.Background(), "njts", "missing"); err == nil {
		t.Error("a missing repo was found")
	}
}

// Folders count against the limits too, whether the archive names them or
// a file's path needs them.
func TestExtractCountsFolders(t *testing.T) {
	var entries []entry
	for i := range 3000 {
		entries = append(entries, entry{name: "top/d" + strings.Repeat("x", i%7) + "/" + string(rune('a'+i%26)) + "/" + itoa(i) + "/", typ: tar.TypeDir})
	}
	many := tarball(t, "", entries...)
	if _, err := Extract(bytes.NewReader(many), t.TempDir(), Limits{MaxDownload: 1 << 20, MaxTotal: 1 << 20, MaxFile: 1024, MaxFiles: 1, MaxDirs: 1000}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("3000 folder entries under a limit of 1000: err = %v", err)
	}
	deep := tarball(t, "", entry{name: "top/" + strings.Repeat("d/", 300) + "f.txt", typ: tar.TypeReg, body: "x"})
	if _, err := Extract(bytes.NewReader(deep), t.TempDir(), Limits{MaxDownload: 1 << 20, MaxTotal: 1 << 20, MaxFile: 1024, MaxFiles: 10, MaxDirs: 100}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("one file 300 folders deep under a limit of 100: err = %v", err)
	}
	// A zero limit is the default one, not no limit.
	st, err := Extract(bytes.NewReader(deep), t.TempDir(), Limits{MaxDownload: 1 << 20, MaxTotal: 1 << 20, MaxFile: 1024, MaxFiles: 10})
	if err != nil || st.Dirs != 300 || st.Files != 1 {
		t.Errorf("stats %+v, err %v", st, err)
	}
	// Folders are counted once, however many entries name or need them.
	same := tarball(t, "", entry{name: "top/a/", typ: tar.TypeDir}, entry{name: "top/a/b/", typ: tar.TypeDir},
		entry{name: "top/a/b/x", typ: tar.TypeReg, body: "1"}, entry{name: "top/a/b/y", typ: tar.TypeReg, body: "2"})
	if st, err := Extract(bytes.NewReader(same), t.TempDir(), DefaultLimits); err != nil || st.Dirs != 2 {
		t.Errorf("stats %+v, err %v", st, err)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }
