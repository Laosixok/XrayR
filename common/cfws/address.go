// Package cfws restores a verified Cloudflare client address on opted-in
// WS and WSS listeners. It never interprets arbitrary forwarding chains.
package cfws

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
)

// Public edge networks verified 2026-12-23 against https://www.cloudflare.com/ips/.
// Keep these local so that startup and requests have no remote dependency.
var edgeNetworks = []netip.Prefix{
	netip.MustParsePrefix("173.245.48.0/20"),
	netip.MustParsePrefix("103.21.244.0/22"),
	netip.MustParsePrefix("103.22.200.0/22"),
	netip.MustParsePrefix("103.31.4.0/22"),
	netip.MustParsePrefix("141.101.64.0/18"),
	netip.MustParsePrefix("108.162.192.0/18"),
	netip.MustParsePrefix("190.93.240.0/20"),
	netip.MustParsePrefix("188.114.96.0/20"),
	netip.MustParsePrefix("197.234.240.0/22"),
	netip.MustParsePrefix("198.41.128.0/17"),
	netip.MustParsePrefix("162.158.0.0/15"),
	netip.MustParsePrefix("104.16.0.0/13"),
	netip.MustParsePrefix("104.24.0.0/14"),
	netip.MustParsePrefix("172.64.0.0/13"),
	netip.MustParsePrefix("131.0.72.0/22"),
	netip.MustParsePrefix("2400:cb00::/32"),
	netip.MustParsePrefix("2606:4700::/32"),
	netip.MustParsePrefix("2803:f800::/32"),
	netip.MustParsePrefix("2405:b500::/32"),
	netip.MustParsePrefix("2405:8100::/32"),
	netip.MustParsePrefix("2a06:98c0::/29"),
	netip.MustParsePrefix("2c0f:f248::/32"),
}

func isEdge(ip netip.Addr) bool {
	for _, block := range edgeNetworks {
		if block.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}

func ValidateDigest(value string) error {
	if len(value) == 2*sha256.Size {
		if _, err := hex.DecodeString(value); err == nil {
			return nil
		}
	}
	return errors.New("CloudflareOriginTokenSHA256 must be a 64-character SHA-256 hex digest")
}

// The shared edge ranges alone do not identify our zone. Authenticate the
// per-origin header before considering the single Cloudflare client address.
// The token does not grant access to the node. User auth stays in Xray.
func clientAddress(peer net.Addr, header http.Header, digest [sha256.Size]byte) net.Addr {
	ip, ok := edgeClient(peer, header)
	if !ok {
		return peer
	}
	token := header.Values("X-Origin-Verify")
	if len(token) != 1 || len(token[0]) != 64 {
		return peer
	}
	sum := sha256.Sum256([]byte(token[0]))
	if subtle.ConstantTimeCompare(sum[:], digest[:]) != 1 {
		return peer
	}
	return &net.TCPAddr{IP: net.IP(ip.AsSlice())}
}

func edgeClient(peer net.Addr, header http.Header) (netip.Addr, bool) {
	tcp, ok := peer.(*net.TCPAddr)
	clients := header.Values("CF-Connecting-IP")
	if !ok || !isEdge(tcp.AddrPort().Addr()) || len(clients) != 1 {
		return netip.Addr{}, false
	}
	ip, err := netip.ParseAddr(clients[0])
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, false
	}
	ip = ip.Unmap()
	return ip, ip.IsGlobalUnicast() && !ip.IsPrivate()
}
