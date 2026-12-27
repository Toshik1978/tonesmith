package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestClientIPResolution(t *testing.T) {
	t.Parallel()

	proxies := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("fd00::/8"),
	}

	tests := []struct {
		name       string
		trusted    []netip.Prefix
		remoteAddr string
		forwarded  []string // X-Forwarded-For header lines, in order
		want       string   // "" for the zero Addr
	}{
		{name: "peer without proxies", remoteAddr: "203.0.113.5:4321", want: "203.0.113.5"},
		{name: "IPv6 peer without proxies", remoteAddr: "[2001:db8::7]:4321", want: "2001:db8::7"},
		{name: "IPv4-mapped peer is unmapped", remoteAddr: "[::ffff:203.0.113.5]:4321", want: "203.0.113.5"},
		{name: "peer zone is dropped", remoteAddr: "[fe80::1%eth0]:4321", want: "fe80::1"},
		{name: "peer without port", remoteAddr: "203.0.113.5", want: "203.0.113.5"},
		{name: "unreadable peer", remoteAddr: "pipe", want: ""},
		{name: "empty peer", remoteAddr: "", want: ""},
		{
			name:       "header ignored when no proxy is trusted",
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"198.51.100.9"},
			want: "10.0.0.1",
		},
		{
			name: "spoofed header from an untrusted peer", trusted: proxies,
			remoteAddr: "203.0.113.5:4321", forwarded: []string{"198.51.100.9"},
			want: "203.0.113.5",
		},
		{
			name: "client named by a trusted proxy", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"198.51.100.9"},
			want: "198.51.100.9",
		},
		{
			name: "trusted proxy without the header", trusted: proxies,
			remoteAddr: "10.0.0.1:4321",
			want:       "10.0.0.1",
		},
		{
			name: "trusted proxy with an empty header", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{""},
			want: "10.0.0.1",
		},
		{
			name: "several trusted hops are skipped", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"198.51.100.9, 10.0.0.3,10.0.0.2"},
			want: "198.51.100.9",
		},
		{
			name: "the address left of the first untrusted hop is the client's claim", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"192.0.2.66, 198.51.100.9, 10.0.0.2"},
			want: "198.51.100.9",
		},
		{
			name: "hops spread over several header lines", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"192.0.2.66, 198.51.100.9", "10.0.0.3", "10.0.0.2"},
			want: "198.51.100.9",
		},
		{
			name: "every hop trusted gives the leftmost", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"10.1.2.3, 10.0.0.2"},
			want: "10.1.2.3",
		},
		{
			name: "IPv6 proxy and client", trusted: proxies,
			remoteAddr: "[fd00::1]:4321", forwarded: []string{"2001:db8::7, fd00::2"},
			want: "2001:db8::7",
		},
		{
			name: "IPv4-mapped trusted peer", trusted: proxies,
			remoteAddr: "[::ffff:10.0.0.1]:4321", forwarded: []string{"198.51.100.9"},
			want: "198.51.100.9",
		},
		{
			name: "IPv4-mapped client is unmapped", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"::ffff:198.51.100.9"},
			want: "198.51.100.9",
		},
		{
			name: "entries with ports", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"[2001:db8::7]:443, 10.0.0.2:80"},
			want: "2001:db8::7",
		},
		{
			name: "malformed entry falls back to the peer", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"unknown"},
			want: "10.0.0.1",
		},
		{
			name: "malformed entry among trusted hops falls back to the peer", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"198.51.100.9, not-an-ip, 10.0.0.2"},
			want: "10.0.0.1",
		},
		{
			name: "empty entry falls back to the peer", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"198.51.100.9,,10.0.0.2"},
			want: "10.0.0.1",
		},
		{
			name: "garbage left of the client is never read", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"<script>, 198.51.100.9"},
			want: "198.51.100.9",
		},
		{
			name: "zoned entry is not trusted by a prefix", trusted: proxies,
			remoteAddr: "10.0.0.1:4321", forwarded: []string{"fe80::9%eth0"},
			want: "fe80::9",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
			req.RemoteAddr = tt.remoteAddr

			for _, value := range tt.forwarded {
				req.Header.Add("X-Forwarded-For", value)
			}

			got := newClientIPResolver(tt.trusted, slog.New(slog.DiscardHandler)).clientIP(req)

			var want netip.Addr
			if tt.want != "" {
				want = netip.MustParseAddr(tt.want)
			}

			if got != want {
				t.Errorf("clientIP = %v, want %v", got, want)
			}
		})
	}
}

// X-Forwarded-For from a peer that is not a trusted proxy is ignored, which is right for a client that sends it,
// but also what happens when a reverse proxy in front is missing from TRUSTED_PROXIES: then every client has the
// proxy's address. The resolver says so once, in the log.
func TestClientIPWarnsOnceOfForwardedForFromAnUntrustedPeer(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer

	resolver := newClientIPResolver([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		slog.New(slog.NewTextHandler(&logs, nil)))

	request := func(remoteAddr string, forwarded ...string) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
		req.RemoteAddr = remoteAddr

		for _, value := range forwarded {
			req.Header.Add("X-Forwarded-For", value)
		}

		resolver.clientIP(req)
	}

	request("203.0.113.5:4321")                  // no header: nothing to say
	request("10.0.0.1:4321", "198.51.100.9")     // a trusted proxy: as configured
	request("[fd00::1]:4321", "  ")              // an empty header says nothing either
	request("192.0.2.7:4321", "  ")              //
	request("203.0.113.5:4321", "198.51.100.9")  // the first from an untrusted peer: warned
	request("203.0.113.6:4321", "198.51.100.10") // and never again
	request("203.0.113.5:4321", "198.51.100.11") //

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "level=WARN") ||
		!strings.Contains(lines[0], "TRUSTED_PROXIES") || !strings.Contains(lines[0], "peer=203.0.113.5") ||
		!strings.Contains(lines[0], "failed sign-ins") {
		t.Errorf("log = %q, want one warning naming TRUSTED_PROXIES and the peer 203.0.113.5", logs.String())
	}
}
