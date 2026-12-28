package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	caddy       = "172.20.0.4:41000"
	tunnel      = "100.100.0.5"
	tailnetUser = "100.101.102.103"
	publicUser  = "203.0.113.9"
)

func testClassifier() clientClassifier {
	return clientClassifier{
		trusted: []netip.Prefix{
			netip.MustParsePrefix("172.16.0.0/12"),
			netip.MustParsePrefix("127.0.0.1/32"),
			netip.MustParsePrefix("::1/128"),
		},
		tunnels: []netip.Prefix{
			netip.MustParsePrefix(tunnel + "/32"),
			netip.MustParsePrefix("fd7a:115c:a1e0::5/128"),
		},
	}
}

type header struct{ name, value string }

func classify(c clientClassifier, peer string, headers ...header) ClientInfo {
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
	r.RemoteAddr = peer

	for _, h := range headers {
		r.Header.Add(h.name, h.value)
	}

	return c.classify(r)
}

func TestClassify(t *testing.T) {
	t.Parallel()

	xff := func(value string) header { return header{"X-Forwarded-For", value} }
	proto := func(value string) header { return header{"X-Forwarded-Proto", value} }
	cfIP := func(value string) header { return header{"CF-Connecting-IP", value} }
	cfRay := header{"CF-Ray", "8f0c1d2e3f4a5b6c-FRA"}

	type want struct {
		real        string
		scheme      string
		cloudflare  bool
		tunnelProxy bool
		tailnet     bool
	}

	tests := map[string]struct {
		peer    string
		headers []header
		want    want
	}{
		// Devices on the tailnet.
		"tailnet device, connected directly": {
			peer: tailnetUser + ":50000",
			want: want{real: tailnetUser, scheme: "http", tailnet: true},
		},
		"tailnet device over IPv6": {
			peer: "[fd7a:115c:a1e0::1234]:50000",
			want: want{real: "fd7a:115c:a1e0::1234", scheme: "http", tailnet: true},
		},
		"tailnet device, IPv4 inside IPv6": {
			peer: "[::ffff:" + tailnetUser + "]:50000",
			want: want{real: tailnetUser, scheme: "http", tailnet: true},
		},
		"tailnet device through the reverse proxy": {
			peer: caddy, headers: []header{xff(tailnetUser), proto("https")},
			want: want{real: tailnetUser, scheme: "https", tailnet: true},
		},
		"tailnet device through two trusted proxies": {
			peer: caddy, headers: []header{xff(tailnetUser + ", 172.20.0.9")},
			want: want{real: tailnetUser, scheme: "http", tailnet: true},
		},

		// The public internet, through cloudflared on a tailnet machine.
		"tunnel to the server itself, no headers": {
			peer: tunnel + ":50000",
			want: want{real: tunnel, scheme: "http", cloudflare: true, tunnelProxy: true},
		},
		"tunnel over IPv6": {
			peer: "[fd7a:115c:a1e0::5]:50000", headers: []header{cfIP(publicUser)},
			want: want{real: publicUser, scheme: "http", cloudflare: true, tunnelProxy: true},
		},
		"tunnel through a proxy that keeps its headers": {
			peer: caddy, headers: []header{xff(publicUser + ", " + tunnel), proto("https"), cfIP(publicUser), cfRay},
			want: want{real: publicUser, scheme: "https", cloudflare: true, tunnelProxy: true},
		},
		"tunnel through a proxy that resets its headers": {
			peer: caddy, headers: []header{
				xff(tunnel), proto("http"), cfIP(publicUser), cfRay, {"CF-Visitor", `{"scheme":"https"}`},
			},
			want: want{real: publicUser, scheme: "https", cloudflare: true, tunnelProxy: true},
		},
		"tunnel without any Cloudflare header": {
			peer: caddy, headers: []header{xff(tunnel)},
			want: want{real: tunnel, scheme: "http", cloudflare: true, tunnelProxy: true},
		},
		"public client claims a tailnet address": {
			peer: caddy, headers: []header{xff(tailnetUser + ", " + publicUser + ", " + tunnel), cfIP(publicUser), cfRay},
			want: want{real: publicUser, scheme: "http", cloudflare: true, tunnelProxy: true},
		},
		"tunnel vouches for a tailnet address": {
			peer: caddy, headers: []header{xff(tailnetUser + ", " + tunnel)},
			want: want{real: tailnetUser, scheme: "http", cloudflare: true, tunnelProxy: true},
		},
		"tunnel names a tailnet address as the visitor": {
			peer: caddy, headers: []header{xff(tunnel), cfIP(tailnetUser)},
			want: want{real: tailnetUser, scheme: "http", cloudflare: true, tunnelProxy: true},
		},
		"tunnel nobody configured, given away by its headers": {
			peer: caddy, headers: []header{xff("100.100.0.77"), cfRay},
			want: want{real: "100.100.0.77", scheme: "http", cloudflare: true},
		},
		"tunnel nobody configured, connected directly": {
			peer: "100.100.0.77:50000", headers: []header{cfIP(publicUser)},
			want: want{real: "100.100.0.77", scheme: "http", cloudflare: true},
		},
		"another tunnel passes on a visitor header its client wrote": {
			peer: caddy, headers: []header{
				xff(publicUser + ", " + tunnel), proto("http"), cfIP("198.51.100.1"), {"CF-Visitor", `{"scheme":"https"}`},
			},
			want: want{real: publicUser, scheme: "http", cloudflare: true, tunnelProxy: true},
		},
		"cloudflared beside the reverse proxy": {
			peer: caddy, headers: []header{xff("172.20.0.8"), cfIP(publicUser), cfRay},
			want: want{real: publicUser, scheme: "http", cloudflare: true},
		},
		"only the loop header left": {
			peer: caddy, headers: []header{xff(tailnetUser), {"CDN-Loop", "Cloudflare; loops=1"}},
			want: want{real: tailnetUser, scheme: "http", cloudflare: true},
		},

		// Headers that must not be believed.
		"internet client connects directly and claims a tailnet address": {
			peer: publicUser + ":50000", headers: []header{xff(tailnetUser), proto("https")},
			want: want{real: publicUser, scheme: "http"},
		},
		"internet client claims an address through the reverse proxy": {
			peer: caddy, headers: []header{xff(tailnetUser + ", " + publicUser)},
			want: want{real: publicUser, scheme: "http"},
		},
		"client of the reverse proxy writes Cloudflare's header": {
			peer: caddy, headers: []header{xff(publicUser), cfIP("198.51.100.1")},
			want: want{real: publicUser, scheme: "http", cloudflare: true},
		},
		"tailnet device writes Cloudflare's header": {
			peer: caddy, headers: []header{xff(tailnetUser), cfIP("198.51.100.1")},
			want: want{real: tailnetUser, scheme: "http", cloudflare: true},
		},
		"tailnet machine forwards for someone else": {
			peer: caddy, headers: []header{xff(publicUser + ", " + tailnetUser)},
			want: want{real: tailnetUser, scheme: "http"},
		},
		"tailnet machine forwards for the tunnel": {
			peer: caddy, headers: []header{xff(tunnel + ", " + tailnetUser)},
			want: want{real: tailnetUser, scheme: "http", cloudflare: true, tunnelProxy: true},
		},
		"visitor scheme without a tunnel": {
			peer: caddy, headers: []header{xff(publicUser), proto("http"), {"CF-Visitor", `{"scheme":"https"}`}},
			want: want{real: publicUser, scheme: "http", cloudflare: true},
		},

		// Input that is broken or missing.
		"nothing but the reverse proxy": {
			peer: caddy,
			want: want{real: "172.20.0.4", scheme: "http"},
		},
		"garbage in the chain": {
			peer: caddy, headers: []header{xff(tailnetUser + ", unknown")},
			want: want{real: "172.20.0.4", scheme: "http"},
		},
		"empty entry in the chain": {
			peer: caddy, headers: []header{xff(tailnetUser + ",")},
			want: want{real: "172.20.0.4", scheme: "http"},
		},
		"chain over several header lines": {
			peer: caddy, headers: []header{xff(tailnetUser), xff(publicUser)},
			want: want{real: publicUser, scheme: "http"},
		},
		"entries with ports": {
			peer: caddy, headers: []header{xff(publicUser + ":1234, [fd7a:115c:a1e0::5]:80")},
			want: want{real: publicUser, scheme: "http", cloudflare: true, tunnelProxy: true},
		},
		"two visitor addresses": {
			peer: caddy, headers: []header{xff(tunnel), cfIP(publicUser), cfIP("198.51.100.1")},
			want: want{real: tunnel, scheme: "http", cloudflare: true, tunnelProxy: true},
		},
		"unknown scheme": {
			peer: caddy, headers: []header{xff(publicUser), proto("javascript")},
			want: want{real: publicUser, scheme: "http"},
		},
		"address just outside the tailnet": {
			peer: "100.128.0.1:50000",
			want: want{real: "100.128.0.1", scheme: "http"},
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			info := classify(testClassifier(), test.peer, test.headers...)

			assert.Equal(t, test.want, want{
				real:        info.RealIP.String(),
				scheme:      info.Scheme,
				cloudflare:  info.ViaCloudflare,
				tunnelProxy: info.ViaTunnelProxy,
				tailnet:     info.DirectTailnet,
			})
		})
	}
}

// A device that the owner lists as a proxy is one, even with a tailnet address: who is
// behind it is unknown.
func TestClassifyTrustedTailnetProxyIsNotADevice(t *testing.T) {
	t.Parallel()

	c := testClassifier()
	c.trusted = append(c.trusted, netip.MustParsePrefix("100.64.0.0/10"))

	assert.False(t, classify(c, tailnetUser+":50000").DirectTailnet)
	assert.False(t, classify(c, caddy, header{"X-Forwarded-For", tailnetUser}).DirectTailnet)
}

func TestClassifyUnreadablePeer(t *testing.T) {
	t.Parallel()

	info := classify(testClassifier(), "@", header{"X-Forwarded-For", tailnetUser})

	assert.Equal(t, ClientInfo{Scheme: "http"}, info)
}

// Whatever a client adds to its own request, a tunnel's traffic stays public.
func FuzzTunnelNeverCountsAsTailnet(f *testing.F) {
	f.Add(tailnetUser, "CF-Ray", "")
	f.Add(tailnetUser+", "+tailnetUser, "X-Real-IP", tailnetUser)
	f.Add("", "X-Forwarded-For", tailnetUser)
	f.Add("[::1]:80,,", "Forwarded", "for="+tailnetUser)

	f.Fuzz(func(t *testing.T, claimed, name, value string) {
		for _, info := range []ClientInfo{
			classify(testClassifier(), tunnel+":50000", header{"X-Forwarded-For", claimed}, header{name, value}),
			classify(testClassifier(), caddy, header{name, value}, header{"X-Forwarded-For", claimed + ", " + tunnel}),
		} {
			if info.DirectTailnet || !info.ViaTunnelProxy || !info.ViaCloudflare {
				t.Fatalf("X-Forwarded-For %q with %s %q gave %+v", claimed, name, value, info)
			}
		}
	})
}
