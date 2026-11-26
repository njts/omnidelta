// Package workspace gets a watched repo's files onto local disk: as a GitHub
// tarball on a Sprite, or from a local folder during development.
//
// The files are only ever read. Nothing in them is run, and a tarball can
// only write regular files and folders inside its own folder.
package workspace

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Limits bound what one tarball may unpack to.
type Limits struct {
	MaxDownload int64 // compressed bytes read
	MaxTotal    int64 // uncompressed bytes written
	MaxFile     int64 // bytes per file; larger files are skipped, not written
	MaxFiles    int   // files written
	MaxDirs     int   // folders made, for folder entries and for files' parents; DefaultLimits' when zero
}

// DefaultLimits fit large application repos, not monorepos of many GB.
var DefaultLimits = Limits{MaxDownload: 512 << 20, MaxTotal: 2 << 30, MaxFile: 64 << 20, MaxFiles: 200_000, MaxDirs: 100_000}

// ErrTooLarge means a repo exceeds the extraction limits.
var ErrTooLarge = errors.New("the repo is larger than the extraction limits")

// Stats describe one extraction.
type Stats struct {
	Files   int
	Dirs    int // folders made
	Bytes   int64
	Skipped int    // links, devices and files over the size limit
	Commit  string // the commit GitHub recorded in the archive, if any
}

// Extract unpacks a gzipped GitHub tarball into dir, which must exist. The
// archive's top-level folder ("owner-repo-sha/") is dropped. Only regular
// files and folders are written: symlinks, hard links and devices are
// skipped. An entry whose path would leave dir fails the extraction.
func Extract(r io.Reader, dir string, lim Limits) (Stats, error) {
	var st Stats
	in := &countingReader{r: io.LimitReader(r, lim.MaxDownload+1)}
	gz, err := gzip.NewReader(in)
	if err != nil {
		return st, fmt.Errorf("read tarball: %w", err)
	}
	defer gz.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return st, err
	}
	defer root.Close()

	tr := tar.NewReader(gz)
	maxDirs := lim.MaxDirs
	if maxDirs <= 0 {
		maxDirs = DefaultLimits.MaxDirs
	}
	// Every folder counts, whether the archive names it or a file's path
	// needs it: a repo's git trees can name millions of folders in a few
	// kilobytes, and each one costs an inode on the Sprite's disk.
	made := map[string]bool{}
	mkdir := func(name string) error {
		if made[name] {
			return nil
		}
		for p := name; p != "." && !made[p]; p = path.Dir(p) {
			made[p] = true
			if st.Dirs++; st.Dirs > maxDirs {
				return ErrTooLarge
			}
		}
		return root.MkdirAll(name, 0o755)
	}
	for {
		h, err := tr.Next()
		if in.n > lim.MaxDownload {
			return st, ErrTooLarge
		}
		if err == io.EOF {
			return st, nil
		}
		if err != nil {
			return st, fmt.Errorf("read tarball: %w", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			st.Commit = h.PAXRecords["comment"]
			continue
		}
		name, ok := stripTop(h.Name)
		if !ok {
			return st, fmt.Errorf("tarball entry %q would be written outside the repo folder", h.Name)
		}
		if name == "" {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := mkdir(name); err != nil {
				return st, err
			}
		case tar.TypeReg:
			if h.Size > lim.MaxFile {
				st.Skipped++
				continue
			}
			if st.Files >= lim.MaxFiles || st.Bytes+h.Size > lim.MaxTotal {
				return st, ErrTooLarge
			}
			if dir := path.Dir(name); dir != "." {
				if err := mkdir(dir); err != nil {
					return st, err
				}
			}
			if err := writeFile(root, name, tr, h.Size); err != nil {
				return st, err
			}
			st.Files++
			st.Bytes += h.Size
		default:
			st.Skipped++
		}
	}
}

// stripTop drops the archive's top-level folder and checks that the rest of
// the path stays inside the extraction folder. Entries at the top level
// itself return "".
func stripTop(name string) (string, bool) {
	name = strings.TrimPrefix(name, "./")
	if strings.HasPrefix(name, "/") || strings.Contains(name, `\`) {
		return "", false
	}
	_, rest, found := strings.Cut(name, "/")
	rest = strings.TrimSuffix(rest, "/")
	if !found || rest == "" {
		return "", true
	}
	if !filepath.IsLocal(rest) || path.Clean(rest) != rest {
		return "", false
	}
	return rest, true
}

// writeFile writes a file whose folder exists.
func writeFile(root *os.Root, name string, r io.Reader, size int64) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.CopyN(f, r, size)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
