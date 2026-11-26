package egress

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8":              true,
		"140.82.112.3":         true,
		"2001:4860:4860::8888": true,
		"127.0.0.1":            false,
		"10.1.2.3":             false,
		"172.16.0.1":           false,
		"192.168.1.1":          false,
		"169.254.169.254":      false,
		"100.64.0.1":           false,
		"198.18.0.1":           false,
		"0.0.0.0":              false,
		"255.255.255.255":      false,
		"::1":                  false,
		"fdaa::3":              false,
		"fe80::1":              false,
		"::ffff:127.0.0.1":     false,
		"64:ff9b::7f00:1":      false,
		"224.0.0.1":            false,
	} {
		if got := Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Public(%s) = %v, want %v", addr, got, want)
		}
	}
}

// The check runs where each connection is made: a server on loopback is
// refused, and so is a public server's redirect to one.
func TestClientReachesPublicAddressesOnly(t *testing.T) {
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("a request reached the loopback server")
	}))
	defer inside.Close()
	c := Client(5 * time.Second)
	if _, err := c.Get(inside.URL + "/api/settings/connections"); !errors.Is(err, ErrNotPublic) {
		t.Errorf("loopback: err = %v", err)
	}
	for _, u := range []string{"https://api.sprites.dev/v1/gateway/list", "https://omnidelta-main-1.sprites.app/api/health", "https://SPRITES.DEV./x"} {
		if _, err := c.Get(u); !errors.Is(err, ErrNotPublic) {
			t.Errorf("%s: err = %v", u, err)
		}
	}
}

type recorder struct{ hosts []string }

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.hosts = append(r.hosts, req.URL.Host)
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: req}, nil
}

func TestGuardRefusesSpritesHostsBeforeDialing(t *testing.T) {
	rec := &recorder{}
	g := guard{rec}
	req, _ := http.NewRequest(http.MethodGet, "https://api.sprites.dev/v1/gateway/github/c1/user", nil)
	if _, err := g.RoundTrip(req); !errors.Is(err, ErrNotPublic) {
		t.Errorf("err = %v", err)
	}
	req, _ = http.NewRequest(http.MethodGet, "https://example.com/tool?go-get=1", nil)
	if _, err := g.RoundTrip(req); err != nil {
		t.Errorf("a public host was refused: %v", err)
	}
	if len(rec.hosts) != 1 || rec.hosts[0] != "example.com" {
		t.Errorf("dialed %v", rec.hosts)
	}
}
