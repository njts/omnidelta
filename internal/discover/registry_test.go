package discover

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

type askedFor struct{ urls []string }

func (a *askedFor) RoundTrip(r *http.Request) (*http.Response, error) {
	a.urls = append(a.urls, r.URL.String())
	return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Request: r}, nil
}

// A go.mod require path is written by whoever wrote the repo: only a valid
// module path is asked where its code lives.
func TestGoGetAsksOnlyValidModulePaths(t *testing.T) {
	asked := &askedFor{}
	f := &Finder{HTTP: &http.Client{Transport: asked}}
	for _, mod := range []string{"127.0.0.1:33991/iptool", "example.com/x@v1", "example.com/../x", "localhost/tool", "example.com/tool"} {
		f.goGetRepo(context.Background(), mod)
	}
	if got := strings.Join(asked.urls, " "); got != "https://example.com/tool?go-get=1" {
		t.Errorf("asked %q", got)
	}
}
