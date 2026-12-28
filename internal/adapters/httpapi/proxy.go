package httpapi

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

const (
	headerForwardedFor   = "X-Forwarded-For"
	headerForwardedProto = "X-Forwarded-Proto"
	headerCFConnectingIP = "Cf-Connecting-Ip"
	headerCFVisitor      = "Cf-Visitor"
	headerCDNLoop        = "Cdn-Loop"

	// Every header Cloudflare adds starts with this, in Go's canonical form.
	cloudflareHeaderPrefix = "Cf-"

	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// The addresses Tailscale gives to devices.
var tailnetRanges = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fd7a:115c:a1e0::/48"),
}

// ClientInfo is who sent a request and which way it came.
type ClientInfo struct {
	// RemoteIP is the other end of the TCP connection, often a proxy. The zero Addr means
	// it could not be read.
	RemoteIP netip.Addr
	// RealIP is the client, as far as trusted proxies vouch for it. It is only as good as the
	// configured lists: a proxy on them is believed.
	RealIP netip.Addr
	// Scheme is what the client used, http or https.
	Scheme string
	// ViaCloudflare means the request came in from the public internet, through a tunnel
	// proxy or with Cloudflare's headers on it.
	ViaCloudflare bool
	// ViaTunnelProxy means one of the configured tunnel proxies carried the request.
	ViaTunnelProxy bool
	// DirectTailnet means a device on the tailnet connected by itself. Only this may be
	// treated as more trusted than the public internet. Tailscale shares its IPv4 range with
	// carrier-grade NAT, so it holds only where such neighbours cannot connect: see
	// ARK_BIND_ADDR in .env.example.
	DirectTailnet bool
}

type clientInfoKey struct{}

// ClientInfoFrom returns what the router found out about the request's client. Outside a
// request it is the zero value, which grants nothing.
func ClientInfoFrom(ctx context.Context) ClientInfo {
	info, _ := ctx.Value(clientInfoKey{}).(ClientInfo)

	return info
}

// clientClassifier tells tailnet devices from the public internet.
//
// A public request that comes through cloudflared on another machine of the tailnet has a
// tailnet address as its peer, just like a device of the owner's. So the address alone
// proves nothing, and every doubt counts against DirectTailnet: a header a client makes up
// can lose it the tailnet's trust, never gain it.
type clientClassifier struct {
	trusted []netip.Prefix
	tunnels []netip.Prefix
}

func (c clientClassifier) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), clientInfoKey{}, c.classify(r))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (c clientClassifier) classify(r *http.Request) ClientInfo {
	info := ClientInfo{
		Scheme:        connectionScheme(r),
		ViaCloudflare: hasCloudflareHeaders(r.Header),
	}

	peer, ok := parseAddrPort(r.RemoteAddr)
	if !ok {
		return info
	}

	info.RemoteIP = peer

	path := c.walk(peer, forwardedFor(r.Header))
	info.RealIP = path.client
	info.ViaTunnelProxy = path.tunnelNamed
	info.ViaCloudflare = info.ViaCloudflare || path.tunnelNamed

	if c.isProxy(peer) {
		// Cloudflare names the visitor and their scheme itself. That is needed when the chain
		// ends at a proxy, as when the proxy next to us dropped what the tunnel had said. A
		// client the chain does name comes first: a proxy that is not cloudflared passes on
		// whatever its own client wrote in these headers.
		scheme, known := forwardedScheme(r.Header, path.endsAtProxy && path.throughTunnel)
		if known {
			info.Scheme = scheme
		}

		if addr, ok := singleAddr(r.Header, headerCFConnectingIP); ok && path.endsAtProxy {
			info.RealIP = addr
		}
	}

	info.DirectTailnet = !info.ViaCloudflare &&
		!path.endsAtProxy &&
		!path.unverified &&
		containsAddr(tailnetRanges, path.client)

	return info
}

type forwardingPath struct {
	// client is the furthest address a trusted proxy vouches for.
	client netip.Addr
	// endsAtProxy means client is itself a known proxy: whoever is behind it is unknown.
	endsAtProxy bool
	// throughTunnel means a tunnel proxy is among the hops that were verified.
	throughTunnel bool
	// tunnelNamed means a tunnel proxy appears anywhere, verified or merely claimed.
	tunnelNamed bool
	// unverified means the header names more hops than could be verified. A client that
	// connects by itself has none, so whoever sent this is forwarding for someone else.
	unverified bool
}

// walk follows the chain from the connection outwards. Each proxy appends the address it
// saw to X-Forwarded-For, so the last entry is the nearest one, and an entry is true only
// if every hop after it is trusted.
func (c clientClassifier) walk(peer netip.Addr, hops []string) forwardingPath {
	path := forwardingPath{
		client:        peer,
		throughTunnel: containsAddr(c.tunnels, peer),
	}

	next := len(hops) - 1
	for ; next >= 0 && c.isProxy(path.client); next-- {
		addr, ok := parseHop(hops[next])
		if !ok {
			break
		}

		path.client = addr
		path.throughTunnel = path.throughTunnel || containsAddr(c.tunnels, addr)
	}

	path.endsAtProxy = c.isProxy(path.client)
	path.unverified = next >= 0
	path.tunnelNamed = path.throughTunnel || slices.ContainsFunc(hops, func(hop string) bool {
		addr, ok := parseHop(hop)

		return ok && containsAddr(c.tunnels, addr)
	})

	return path
}

func (c clientClassifier) isProxy(addr netip.Addr) bool {
	return containsAddr(c.trusted, addr) || containsAddr(c.tunnels, addr)
}

func containsAddr(prefixes []netip.Prefix, addr netip.Addr) bool {
	return slices.ContainsFunc(prefixes, func(prefix netip.Prefix) bool { return prefix.Contains(addr) })
}

func connectionScheme(r *http.Request) string {
	if r.TLS != nil {
		return schemeHTTPS
	}

	return schemeHTTP
}

func hasCloudflareHeaders(header http.Header) bool {
	for name := range header {
		if strings.HasPrefix(name, cloudflareHeaderPrefix) {
			return true
		}
	}

	return slices.ContainsFunc(header.Values(headerCDNLoop), func(value string) bool {
		return strings.Contains(strings.ToLower(value), "cloudflare")
	})
}

// forwardedFor lists the hops, nearest last. The header may come more than once.
func forwardedFor(header http.Header) []string {
	values := header.Values(headerForwardedFor)
	if len(values) == 0 {
		return nil
	}

	return strings.Split(strings.Join(values, ","), ",")
}

// forwardedScheme is the scheme the client used, as the proxies say. Between Cloudflare
// and the tunnel's far end the request may travel as plain HTTP, which the nearest proxy
// then reports, so askCloudflare takes what Cloudflare saw first.
func forwardedScheme(header http.Header, askCloudflare bool) (string, bool) {
	if askCloudflare {
		var visitor struct {
			Scheme string `json:"scheme"`
		}

		if err := json.Unmarshal([]byte(header.Get(headerCFVisitor)), &visitor); err == nil {
			if scheme, ok := knownScheme(visitor.Scheme); ok {
				return scheme, true
			}
		}
	}

	values := strings.Split(strings.Join(header.Values(headerForwardedProto), ","), ",")

	return knownScheme(values[len(values)-1])
}

func knownScheme(raw string) (string, bool) {
	switch scheme := strings.ToLower(strings.TrimSpace(raw)); scheme {
	case schemeHTTP, schemeHTTPS:
		return scheme, true
	default:
		return "", false
	}
}

// singleAddr reads a header that holds one address. Sent twice, it is ambiguous and
// ignored.
func singleAddr(header http.Header, name string) (netip.Addr, bool) {
	values := header.Values(name)
	if len(values) != 1 {
		return netip.Addr{}, false
	}

	return parseAddr(strings.TrimSpace(values[0]))
}

// parseHop reads an entry of X-Forwarded-For, which some proxies write with a port.
func parseHop(raw string) (netip.Addr, bool) {
	raw = strings.TrimSpace(raw)
	if addr, ok := parseAddr(raw); ok {
		return addr, true
	}

	return parseAddrPort(raw)
}

func parseAddrPort(raw string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		return netip.Addr{}, false
	}

	return parseAddr(host)
}

// parseAddr reads an address in the one form it is compared in: IPv4 as IPv4, even when it
// was written inside IPv6, and without a zone.
func parseAddr(raw string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, false
	}

	return addr.Unmap().WithZone(""), true
}
