package httpapi

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
)

// forwardedForHeader lists the addresses a request passed through, client first, each proxy appending the
// address it received the request from.
const forwardedForHeader = "X-Forwarded-For"

// clientIPResolver finds the address of the client a request comes from: the peer of the
// connection, unless that peer is one of the operator's trusted reverse proxies (TRUSTED_PROXIES), in which case
// X-Forwarded-For names the client.
//
// The header is read from the right, because each proxy appends to it and only the entries written by trusted
// proxies can be believed: the resolver skips the entries that are themselves trusted proxies and takes the first
// one that is not. Anything further left was written by the client and is never read, so a client cannot choose
// its address by sending the header. When every entry is a trusted proxy, nothing was written by the client and the
// leftmost entry is the address. A malformed entry within the trusted part makes the header unusable, and the
// peer is used instead.
//
// The header from a peer that is not trusted is ignored. That is also what happens when a reverse proxy in front is
// missing from TRUSTED_PROXIES: then every client has the proxy's address, and the limit on failed sign-ins of one
// address counts them all as one. So the first such request is logged as a warning; later ones are not, so a client
// cannot flood the log.
type clientIPResolver struct {
	trusted []netip.Prefix
	logger  *slog.Logger
	warned  *atomic.Bool
}

// newClientIPResolver returns a resolver that believes X-Forwarded-For from the networks in trusted and warns on
// logger the first time the header comes from elsewhere.
func newClientIPResolver(trusted []netip.Prefix, logger *slog.Logger) clientIPResolver {
	return clientIPResolver{trusted: trusted, logger: logger, warned: new(atomic.Bool)}
}

// clientIP returns the address of the client of r, an IPv4-mapped IPv6 address as IPv4 and without an IPv6 zone,
// or the zero Addr when the peer address cannot be read.
func (c clientIPResolver) clientIP(r *http.Request) netip.Addr {
	peer, ok := peerAddr(r.RemoteAddr)
	if !ok {
		return netip.Addr{}
	}

	hops := forwardedHops(r.Header.Values(forwardedForHeader))

	if !c.isTrusted(peer) {
		if len(hops) > 0 && c.warned.CompareAndSwap(false, true) {
			c.logger.WarnContext(r.Context(), "ignoring X-Forwarded-For from a peer that is not a trusted proxy; "+
				"if a reverse proxy is in front, list it in TRUSTED_PROXIES, "+
				"or every client has its address and failed sign-ins are limited for all of them together "+
				"(logged once)",
				"peer", peer.String())
		}

		return peer
	}

	if len(hops) == 0 {
		return peer
	}

	var client netip.Addr

	for _, hop := range slices.Backward(hops) {
		addr, valid := forwardedAddr(hop)
		if !valid {
			return peer
		}

		client = addr
		if !c.isTrusted(addr) {
			break
		}
	}

	// Either the first untrusted hop or, when every hop is a trusted proxy, the leftmost one.
	return client
}

// clientAddrKey is the context key under which the middleware stores the address of the request's client.
type clientAddrKey struct{}

// clientAddrFrom returns the address of the client of the request of ctx, or the zero Addr when it is unknown.
func clientAddrFrom(ctx context.Context) netip.Addr {
	addr, ok := ctx.Value(clientAddrKey{}).(netip.Addr)
	if !ok {
		return netip.Addr{}
	}

	return addr
}

// middleware puts the address of each request's client into its context. It copies the request, so it must run
// outside the metrics middleware, which has to see the request that the mux routes.
func (c clientIPResolver) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientAddrKey{}, c.clientIP(r))))
	})
}

// isTrusted reports whether addr is in one of the trusted proxy networks.
func (c clientIPResolver) isTrusted(addr netip.Addr) bool {
	return slices.ContainsFunc(c.trusted, func(prefix netip.Prefix) bool { return prefix.Contains(addr) })
}

// peerAddr parses the peer address of a connection, host:port or a bare address.
func peerAddr(remoteAddr string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}

	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}

	return normalizeAddr(addr), true
}

// forwardedHops splits the X-Forwarded-For header lines, in the order they arrived, into their comma-separated
// entries. A header that is absent or empty has no hops.
func forwardedHops(values []string) []string {
	joined := strings.Join(values, ",")
	if strings.TrimSpace(joined) == "" {
		return nil
	}

	return strings.Split(joined, ",")
}

// forwardedAddr parses one X-Forwarded-For entry: an address, optionally with a port as some proxies write it.
func forwardedAddr(entry string) (netip.Addr, bool) {
	entry = strings.TrimSpace(entry)

	if addr, err := netip.ParseAddr(entry); err == nil {
		return normalizeAddr(addr), true
	}

	if addrPort, err := netip.ParseAddrPort(entry); err == nil {
		return normalizeAddr(addrPort.Addr()), true
	}

	return netip.Addr{}, false
}

// normalizeAddr returns addr as compared and stored: an IPv4-mapped IPv6 address as IPv4, without an IPv6 zone
// (a zoned address never matches a prefix).
func normalizeAddr(addr netip.Addr) netip.Addr {
	return addr.Unmap().WithZone("")
}
