// Package egress makes HTTP clients for addresses that lower-trust data
// chooses: a module path in a repo, a link in registry metadata, a page a
// search found. They reach public addresses only, checked as each
// connection is made, so neither a redirect nor a name that resolves to a
// private address leads back to the Sprite, its network or the Sprites API.
package egress

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

// ErrNotPublic means a request was refused because of where it would go.
var ErrNotPublic = errors.New("egress: not a public address")

// special are address ranges that are neither private nor loopback but
// still not the public internet: shared address space, benchmarking, the
// IETF protocol block, and the NAT64 prefix that can wrap any IPv4 address.
var special = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("64:ff9b::/96"),
}

// Public reports whether ip is an address on the public internet.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, p := range special {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// spritesHost reports whether host is the Sprites API or a Sprite's URL,
// which a Sprite reaches only through clients made for them.
func spritesHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return h == "sprites.dev" || strings.HasSuffix(h, ".sprites.dev") || h == "sprites.app" || strings.HasSuffix(h, ".sprites.app")
}

// guard refuses the Sprites hosts by name, on the first request and on
// every redirect, before anything is dialed.
type guard struct{ next http.RoundTripper }

func (g guard) RoundTrip(r *http.Request) (*http.Response, error) {
	if spritesHost(r.URL.Hostname()) {
		return nil, fmt.Errorf("%w: %s", ErrNotPublic, r.URL.Hostname())
	}
	return g.next.RoundTrip(r)
}

// maxRedirects is how many redirects a request follows.
const maxRedirects = 5

// Client returns a client that connects only to public addresses. The check
// runs on the address each connection is actually made to, after the name
// is resolved, so it holds for every redirect and against a name that
// resolves differently the second time. Proxies from the environment are
// not used: they would make the proxy the address that is checked.
func Client(timeout time.Duration) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || !Public(ip) {
				return fmt.Errorf("%w: %s", ErrNotPublic, address)
			}
			return nil
		}}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = d.DialContext
	return &http.Client{Timeout: timeout, Transport: guard{t},
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("egress: more than %d redirects", maxRedirects)
			}
			return nil
		}}
}
