package icons

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// This file keeps a page on the internet from having Bench, as it fetches
// the page's icon, ask something on this Mac or the local network: a
// page names its icons itself, and a site it names can redirect Bench
// anywhere. macOS asks the user before a page's own requests go there. A
// page that's on this Mac or the local network itself, such as a
// development server or an intranet, may keep its icons there.

// errLocal refuses to fetch an icon from this Mac or the local network for
// a page that isn't there itself.
var errLocal = errors.New("a page on the internet can't have an icon on this Mac or the local network")

// publicKey is the context key that publicOnly sets.
type publicKey struct{}

// forPage returns a context for fetching the icons of the page at pageURL
// with NewClient's client: unless the page is on this Mac or the local
// network, the client then fetches nothing from there. It looks up the
// page's host. If that fails, the page counts as one on the internet.
func forPage(ctx context.Context, pageURL string) context.Context {
	u, err := url.Parse(pageURL)
	if err == nil && isLocalHost(ctx, u.Hostname()) {
		return ctx
	}
	return context.WithValue(ctx, publicKey{}, true)
}

// publicOnly reports whether a fetch with ctx mustn't go to this Mac or the
// local network.
func publicOnly(ctx context.Context) bool {
	only, _ := ctx.Value(publicKey{}).(bool)
	return only
}

// isLocalHost reports whether a host is on this Mac or the local network,
// by its address, its name, or the addresses its name has.
func isLocalHost(ctx context.Context, host string) bool {
	if localName(host) {
		return true
	}
	if _, err := netip.ParseAddr(host); err == nil || host == "" {
		return false // localName has looked at an address.
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if isLocal(a) {
			return true
		}
	}
	return false
}

// localName reports whether a host is, by itself, a local address, or a name
// for one: localhost, or a name in localhost or local.
func localName(host string) bool {
	if a, err := netip.ParseAddr(host); err == nil {
		return isLocal(a)
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local")
}

// shared is the range of addresses for use inside a provider's network,
// which VPNs such as Tailscale use for theirs.
var shared = netip.MustParsePrefix("100.64.0.0/10")

// isLocal reports whether an address is on this Mac or the local network.
func isLocal(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast() || shared.Contains(a)
}

// guard is the transport of NewClient's client. For a page on the internet
// (forPage), it refuses a request to a local address, and one to a name
// that turns out to have one, as it connects.
type guard struct {
	base *http.Transport
}

// newGuard returns a guard over a copy of Go's default transport.
func newGuard() *guard {
	base := http.DefaultTransport.(*http.Transport).Clone()
	// Its connections aren't kept, so that a page on the internet can't use
	// one made for a local page.
	base.DisableKeepAlives = true
	dialer := &net.Dialer{Timeout: 10 * time.Second, ControlContext: refuseLocal}
	base.DialContext = dialer.DialContext
	return &guard{base: base}
}

// refuseLocal refuses a connection to a local address with a context that
// allows only public ones. The dialer calls it with the address that it has
// looked up, so nothing can change it since.
func refuseLocal(ctx context.Context, _, address string, _ syscall.RawConn) error {
	if !publicOnly(ctx) {
		return nil
	}
	if at, err := netip.ParseAddrPort(address); err != nil || isLocal(at.Addr()) {
		return errLocal
	}
	return nil
}

// RoundTrip makes one request: Fetch's, or a redirect of it.
func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	if publicOnly(req.Context()) {
		if localName(req.URL.Hostname()) {
			return nil, errLocal
		}
		if proxy, err := g.base.Proxy(req); err == nil && proxy != nil {
			// The connection is to the proxy, which may be local, and which
			// looks the name up itself.
			req = req.WithContext(context.WithValue(req.Context(), publicKey{}, false))
		}
	}
	return g.base.RoundTrip(req)
}
