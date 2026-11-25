package objstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/njts/omnidelta/internal/gateway"
)

func testStore(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.Get(ctx, "snapshots/a/1.txt"); !errors.Is(err, ErrNotFound) {
		t.Errorf("%s: missing object: err = %v", s.Name(), err)
	}
	if err := s.Put(ctx, "snapshots/a/1.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if b, err := s.Get(ctx, "snapshots/a/1.txt"); err != nil || string(b) != "hello" {
		t.Errorf("%s: got %q, err %v", s.Name(), b, err)
	}
	for _, bad := range []string{"", "../escape", "/abs", "a/../../b", `a\b`, "a//b"} {
		if err := s.Put(ctx, bad, []byte("x")); err == nil {
			t.Errorf("%s: key %q was accepted", s.Name(), bad)
		}
	}
}

func TestDisk(t *testing.T) {
	testStore(t, Disk{Root: filepath.Join(t.TempDir(), "objects")})
}

func TestTigris(t *testing.T) {
	var mu sync.Mutex
	objects := map[string]string{}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/list" {
			fmt.Fprintf(w, `{"connections":[{"id":"t","provider":"tigris","gateway_base_url":%q}]}`, srv.URL+"/gw")
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/gw/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			if _, exists := objects[key]; exists && !strings.Contains(key, "/") {
				http.Error(w, "<Error><Code>BucketAlreadyExists</Code></Error>", http.StatusConflict)
				return
			}
			b, _ := io.ReadAll(r.Body)
			objects[key] = string(b)
		case http.MethodGet:
			if r.URL.Query().Has("max-keys") {
				return // listing the bucket: 200
			}
			v, ok := objects[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			io.WriteString(w, v)
		}
	}))
	defer srv.Close()
	tg := &Tigris{GW: &gateway.Client{HTTP: srv.Client(), ListURL: srv.URL + "/list"}, Bucket: "omnidelta-test"}
	if err := tg.EnsureBucket(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := tg.EnsureBucket(context.Background()); err != nil {
		t.Errorf("a bucket created before was refused: %v", err)
	}
	testStore(t, tg)
	if _, ok := objects["omnidelta-test/snapshots/a/1.txt"]; !ok {
		t.Errorf("objects = %v, want the bucket in the path", objects)
	}
}

func TestBucketNameIsKept(t *testing.T) {
	file := filepath.Join(t.TempDir(), "bucket")
	a, err := BucketName(file)
	if err != nil || !strings.HasPrefix(a, "omnidelta-") {
		t.Fatalf("name %q, err %v", a, err)
	}
	if b, _ := BucketName(file); b != a {
		t.Errorf("second call = %q, want %q", b, a)
	}
}
