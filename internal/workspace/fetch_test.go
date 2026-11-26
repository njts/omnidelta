package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSnapshotDirFallsBackToTheNewestSnapshot(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "njts", "omnidelta-demo")
	old, newer := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for i, sha := range []string{old, newer} {
		os.MkdirAll(filepath.Join(base, sha), 0o755)
		at := time.Now().Add(time.Duration(i-2) * time.Hour)
		os.Chtimes(filepath.Join(base, sha), at, at)
	}
	os.MkdirAll(filepath.Join(base, ".fetch-123"), 0o755)
	if got := SnapshotDir(root, "njts", "omnidelta-demo", old); got != filepath.Join(base, old) {
		t.Errorf("with the commit on disk: %s", got)
	}
	if got := SnapshotDir(root, "NJTS", "omnidelta-demo", strings.Repeat("c", 40)); got != filepath.Join(base, newer) {
		t.Errorf("with the commit pruned: %s, want the newest", got)
	}
	if got := SnapshotDir(root, "njts", "nothing", old); got != "" {
		t.Errorf("with nothing on disk: %q", got)
	}
}
