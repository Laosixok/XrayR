package cfws

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/xtls/xray-core/transport/internet/stat"
	ws "github.com/xtls/xray-core/transport/internet/websocket"
)

func signRequest(t *testing.T, key ed25519.PrivateKey, host, path, ip string, stamp int64) string {
	t.Helper()
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	msg := fmt.Sprintf("xrayr-ws-v1\n%d\n%x\n%s\n%s\n%s", stamp, nonce, host, path, ip)
	return fmt.Sprintf("v1.%d.%x.%x", stamp, nonce, ed25519.Sign(key, []byte(msg)))
}

func TestCloudflareWSProof(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "short", strings.Repeat("0", 64), strings.Repeat("z", 64)} {
		if ValidateWSPublicKey(bad) == nil {
			t.Fatal("invalid key accepted")
		}
	}
	const host, path, ip = "node.example.com:2082", "/api/v1", "192.0.2.8"
	now := time.Now().Unix()
	edge := &net.TCPAddr{IP: net.IP(edgeNetworks[0].Addr().Next().AsSlice())}
	direct := &net.TCPAddr{IP: net.ParseIP("192.0.2.1")}
	request := func() *http.Request {
		r := httptest.NewRequest("GET", "http://"+host+path+"?ed=256", nil)
		r.Header.Set("CF-Connecting-IP", ip)
		r.Header.Set(proofHeader, signRequest(t, priv, host, path, ip, now))
		r.Header.Set("X-Forwarded-For", "192.0.2.99")
		return r
	}
	for _, tc := range []struct {
		name   string
		change func(*http.Request)
	}{
		{"missing", func(r *http.Request) { r.Header.Del(proofHeader) }},
		{"static-token", func(r *http.Request) {
			r.Header.Del(proofHeader)
			token, _ := credentials()
			r.Header.Set("X-Origin-Verify", token)
		}},
		{"duplicate-proof", func(r *http.Request) { r.Header.Add(proofHeader, r.Header.Get(proofHeader)) }},
		{"duplicate-ip", func(r *http.Request) { r.Header.Add("CF-Connecting-IP", ip) }},
		{"different-ip", func(r *http.Request) { r.Header.Set("CF-Connecting-IP", "192.0.2.9") }},
		{"different-host", func(r *http.Request) { r.Host = "other.example.com:2082" }},
		{"different-port", func(r *http.Request) { r.Host = "node.example.com" }},
		{"different-path", func(r *http.Request) { r.URL.Path = "/other" }},
		{"wrong-transport", func(r *http.Request) { r.TLS = &tls.ConnectionState{} }},
		{"malformed", func(r *http.Request) { r.Header.Set(proofHeader, "v1.bad") }},
		{"expired", func(r *http.Request) { r.Header.Set(proofHeader, signRequest(t, priv, host, path, ip, now-31)) }},
		{"future", func(r *http.Request) { r.Header.Set(proofHeader, signRequest(t, priv, host, path, ip, now+31)) }},
		{"worker-placeholder", func(r *http.Request) {
			r.Header.Set("CF-Connecting-IP", crossZoneWorker.String())
			r.Header.Set(proofHeader, signRequest(t, priv, host, path, crossZoneWorker.String(), now))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := request()
			tc.change(r)
			v := wsVerifier{key: pub}
			if v.clientAddress(edge, r, now) != edge || len(v.seen) != 0 {
				t.Fatal("unexpected trust or cache insertion")
			}
		})
	}
	r := request()
	v := wsVerifier{key: pub}
	if v.clientAddress(direct, r, now) != direct {
		t.Fatal("direct connection changed")
	}
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v.clientAddress(edge, r, now).(*net.TCPAddr).IP.String() == ip {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatal("expected exactly one accepted proof")
	}
	r.Host = "Node.Example.Com:80"
	r.Header.Set("CF-Connecting-IP", "2001:db8::8")
	r.Header.Set(proofHeader, signRequest(t, priv, "node.example.com", path, "2001:db8::8", now+31))
	if v.clientAddress(edge, r, now+31).(*net.TCPAddr).IP.String() != "2001:db8::8" || len(v.seen) != 1 {
		t.Fatal("default port, IPv6 or nonce expiry failed")
	}
}

func TestCloudflareWorkerInterop(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("requires Node.js 20+ for the Worker fixture")
	}
	out, err := exec.Command(node, "../../tests/ws-worker.test.mjs", "--fixture").Output()
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ PublicKey, Host, Path, IP, Proof string }
	if err = json.Unmarshal(out, &f); err != nil {
		t.Fatal(err)
	}
	key, err := parseWSPublicKey(f.PublicKey)
	if err != nil || hex.EncodeToString(key) != f.PublicKey || f.Host != "node.example.com:2082" {
		t.Fatal("unexpected Worker fixture")
	}
	// Deliver the unmodified Worker proof through a real Upgrade. The public
	// Host port is 2082, while the origin is an ephemeral loopback port.
	addresses := make(chan string, 2)
	h := &originHandler{config: &ws.Config{Path: f.Path}, proofs: &wsVerifier{key: key}}
	h.accept = func(c stat.Connection) {
		defer c.Close()
		addresses <- c.RemoteAddr().(*net.TCPAddr).IP.String()
	}
	s := httptest.NewUnstartedServer(h)
	edges := &edgeListener{Listener: s.Listener}
	edges.count.Store(14) // First two Cloudflare IPv6 networks.
	s.Listener = edges
	s.Start()
	defer s.Close()
	headers := http.Header{}
	headers.Set("Host", f.Host)
	headers.Set("CF-Connecting-IP", f.IP)
	headers.Set(proofHeader, f.Proof)
	dial := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	for _, want := range []string{f.IP, edgeNetworks[16].Addr().Next().String()} {
		c, _, err := dial.Dial("ws"+strings.TrimPrefix(s.URL, "http")+f.Path, headers)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		select {
		case got := <-addresses:
			if got != want {
				t.Fatalf("Worker proof or replay fallback: got %s, want %s", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing upgraded connection")
		}
	}
}
