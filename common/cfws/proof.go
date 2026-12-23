package cfws

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
)

const (
	proofHeader      = "X-XrayR-WS-Proof"
	proofSkewSeconds = 30
	maxNonces        = 65536
)

// Cloudflare substitutes this address for the visitor on cross-zone subrequests.
var crossZoneWorker = netip.MustParseAddr("2a06:98c0:3600::103")

func parseWSPublicKey(value string) (ed25519.PublicKey, error) {
	var key [ed25519.PublicKeySize]byte
	if len(value) == hex.EncodedLen(len(key)) {
		if _, err := hex.Decode(key[:], []byte(value)); err == nil && key != [ed25519.PublicKeySize]byte{} {
			return key[:], nil
		}
	}
	return nil, errors.New("CloudflareWSPublicKey requires a 64-character hexadecimal Ed25519 public key")
}

func ValidateWSPublicKey(value string) error {
	_, err := parseWSPublicKey(value)
	return err
}

// One verifier per plain WS listener. Only validated proofs are remembered.
// Full cache, clock drift, replays and unsigned connections all retain the
// TCP peer, without changing the original user authentication or accounting.
type wsVerifier struct {
	key       ed25519.PublicKey
	mu        sync.Mutex
	seen      map[[16]byte]int64
	lastSweep int64
}

func (v *wsVerifier) remember(nonce [16]byte, expires, now int64) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.seen == nil {
		v.seen = make(map[[16]byte]int64)
	}
	if now > v.lastSweep {
		for n, until := range v.seen {
			if until < now {
				delete(v.seen, n)
			}
		}
		v.lastSweep = now
	}
	if _, duplicate := v.seen[nonce]; duplicate || len(v.seen) >= maxNonces {
		return false
	}
	v.seen[nonce] = expires
	return true
}

// Match the Worker URL's public HTTP authority, not the local listener port.
// The original WebSocket handshake is already checked by the upgrader.
func (v *wsVerifier) clientAddress(peer net.Addr, r *http.Request, now int64) net.Addr {
	ip, ok := edgeClient(peer, r.Header)
	proofs := r.Header.Values(proofHeader)
	if !ok || ip == crossZoneWorker || r.TLS != nil || r.Method != http.MethodGet || r.Host == "" ||
		len(proofs) != 1 || len(proofs[0]) > 185 {
		return peer
	}
	parts := strings.Split(proofs[0], ".")
	var nonce [16]byte
	var sig [ed25519.SignatureSize]byte
	if len(parts) != 4 || parts[0] != "v1" || len(parts[2]) != hex.EncodedLen(len(nonce)) || len(parts[3]) != hex.EncodedLen(len(sig)) {
		return peer
	}
	stamp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || stamp < now-proofSkewSeconds || stamp > now+proofSkewSeconds {
		return peer
	}
	if _, err := hex.Decode(nonce[:], []byte(parts[2])); err != nil {
		return peer
	}
	if _, err := hex.Decode(sig[:], []byte(parts[3])); err != nil {
		return peer
	}
	host := strings.TrimSuffix(strings.ToLower(r.Host), ":80")
	message := strings.Join([]string{
		"xrayr-ws-v1", parts[1], parts[2], host, r.URL.EscapedPath(), r.Header.Get("CF-Connecting-IP"),
	}, "\n")
	if !ed25519.Verify(v.key, []byte(message), sig[:]) || !v.remember(nonce, stamp+proofSkewSeconds, now) {
		return peer
	}
	return &net.TCPAddr{IP: net.IP(ip.AsSlice())}
}
