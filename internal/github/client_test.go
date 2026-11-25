package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
)

// fakeGitHub serves a gateway list and the few GitHub endpoints the client
// uses. The first branch lookup fails with 503 to exercise the retry.
func fakeGitHub(t *testing.T) (*Client, *atomic.Int32) {
	t.Helper()
	saved := backoff
	backoff = func(int) time.Duration { return time.Millisecond }
	t.Cleanup(func() { backoff = saved })
	var branchCalls atomic.Int32
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("GET /list", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"connections":[{"id":"c1","provider":"github","gateway_base_url":%q}]}`, srv.URL+"/gw")
	})
	mux.HandleFunc("GET /gw/repos/njts/omnidelta-demo", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"full_name":"njts/omnidelta-demo","default_branch":"main","private":true,"owner":{"login":"njts"}}`)
	})
	mux.HandleFunc("GET /gw/repos/njts/omnidelta-demo/branches/main", func(w http.ResponseWriter, r *http.Request) {
		if branchCalls.Add(1) == 1 {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, `{"name":"main","commit":{"sha":"4897093aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}`)
	})
	mux.HandleFunc("GET /gw/repos/njts/omnidelta-demo/tarball/{ref}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/codeload/"+r.PathValue("ref")+"?token=SECRET", http.StatusFound)
	})
	mux.HandleFunc("GET /codeload/{ref}", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "SECRET" {
			http.Error(w, "no token", http.StatusForbidden)
			return
		}
		io.WriteString(w, "tarball of "+r.PathValue("ref"))
	})
	mux.HandleFunc("GET /gw/repos/njts/missing", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Client{GW: &gateway.Client{HTTP: srv.Client(), ListURL: srv.URL + "/list"}}, &branchCalls
}

func TestHeadSHAAndTarball(t *testing.T) {
	c, branchCalls := fakeGitHub(t)
	ctx := context.Background()
	sha, err := c.HeadSHA(ctx, "njts", "omnidelta-demo")
	if err != nil {
		t.Fatal(err)
	}
	if sha != "4897093aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || branchCalls.Load() != 2 {
		t.Errorf("sha %q after %d branch calls", sha, branchCalls.Load())
	}
	body, err := c.Tarball(ctx, "njts", "omnidelta-demo", sha)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if b, _ := io.ReadAll(body); string(b) != "tarball of "+sha {
		t.Errorf("tarball body = %q", b)
	}
}

func TestErrorsAreNotRetriedOrLeaked(t *testing.T) {
	c, _ := fakeGitHub(t)
	_, err := c.Repo(context.Background(), "njts", "missing")
	var se *gateway.StatusError
	if !errors.As(err, &se) || se.Status != http.StatusNotFound {
		t.Fatalf("err = %v, want a 404 StatusError", err)
	}

	broken := &Client{GW: &gateway.Client{HTTP: http.DefaultClient, ListURL: "http://127.0.0.1:1/list"}}
	if _, err := broken.Repo(context.Background(), "njts", "omnidelta-demo"); err == nil {
		t.Error("no error without a gateway")
	}

	in := fmt.Errorf("github /x: %w", &url.Error{Op: "Get", URL: "https://codeload.github.com/o/r/legacy.tar.gz/main?token=SECRET",
		Err: errors.New("connection reset")})
	if out := redact(in); strings.Contains(out.Error(), "SECRET") {
		t.Errorf("redacted error still holds the token: %v", out)
	}
}
