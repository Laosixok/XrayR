package cfws

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/XrayR-project/XrayR/api"
	"github.com/XrayR-project/XrayR/api/sspanel"
	"github.com/XrayR-project/XrayR/common/limiter"
	"github.com/gorilla/websocket"
	"github.com/xtls/xray-core/transport/internet/stat"
	ws "github.com/xtls/xray-core/transport/internet/websocket"
)

func credentials() (string, [sha256.Size]byte) {
	var b [32]byte
	rand.Read(b[:])
	token := hex.EncodeToString(b[:])
	return token, sha256.Sum256([]byte(token))
}

func TestCloudflareAddress(t *testing.T) {
	token, digest := credentials()
	wrong, _ := credentials()
	if ValidateDigest(hex.EncodeToString(digest[:])) != nil || ValidateDigest("short") == nil || ValidateDigest(strings.Repeat("z", 64)) == nil {
		t.Fatal("digest validation failed")
	}
	for _, prefix := range edgeNetworks {
		peer := &net.TCPAddr{IP: net.IP(prefix.Addr().Next().AsSlice()), Port: 443}
		for _, test := range []struct{ raw, want string }{
			{"192.0.2.8", "192.0.2.8"},
			{"::ffff:192.0.2.8", "192.0.2.8"},
			{"2001:0db8::8", "2001:db8::8"},
		} {
			h := http.Header{}
			h.Set("X-Origin-Verify", token)
			h.Set("CF-Connecting-IP", test.raw)
			h.Set("X-Forwarded-For", "192.0.2.31")
			got := clientAddress(peer, h, digest).(*net.TCPAddr)
			if got.IP.String() != test.want {
				t.Fatalf("%s: unexpected address %v", prefix, got)
			}
		}
	}
	edge := &net.TCPAddr{IP: net.IP(edgeNetworks[0].Addr().Next().AsSlice()), Port: 443}
	direct := &net.TCPAddr{IP: net.ParseIP("192.0.2.100"), Port: 443}
	for _, test := range []struct {
		name        string
		peer        net.Addr
		tokens, ips []string
	}{
		{"direct", direct, []string{token}, []string{"192.0.2.8"}},
		{"missing-token", edge, nil, []string{"192.0.2.8"}},
		{"other-origin", edge, []string{wrong}, []string{"192.0.2.8"}},
		{"duplicate-token", edge, []string{token, token}, []string{"192.0.2.8"}},
		{"missing-IP", edge, []string{token}, nil},
		{"duplicate-IP", edge, []string{token}, []string{"192.0.2.1", "192.0.2.2"}},
		{"list", edge, []string{token}, []string{"192.0.2.1,192.0.2.2"}},
		{"port", edge, []string{token}, []string{"192.0.2.1:80"}},
		{"private", edge, []string{token}, []string{"10.0.0.1"}},
		{"loopback", edge, []string{token}, []string{"::1"}},
		{"zone", edge, []string{token}, []string{"2001:db8::1%eth0"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := http.Header{}
			for _, v := range test.tokens {
				h.Add("X-Origin-Verify", v)
			}
			for _, v := range test.ips {
				h.Add("CF-Connecting-IP", v)
			}
			h.Set("X-Forwarded-For", "192.0.2.30")
			if clientAddress(test.peer, h, digest) != test.peer {
				t.Fatal("expected original peer")
			}
		})
	}
}

// Present synthetic edge addresses on a loopback-only server.
type edgeListener struct {
	net.Listener
	count atomic.Uint32
}
type edgeConn struct {
	net.Conn
	peer net.Addr
}

func (c *edgeConn) RemoteAddr() net.Addr { return c.peer }
func (l *edgeListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	ip := edgeNetworks[l.count.Add(1)%uint32(len(edgeNetworks))].Addr().Next()
	return &edgeConn{conn, &net.TCPAddr{IP: net.IP(ip.AsSlice()), Port: 443}}, nil
}

func TestCloudflareWSSOnlineReport(t *testing.T) {
	testOnlineReport(t, false)
}

func TestCloudflareWSOnlineReport(t *testing.T) {
	testOnlineReport(t, true)
}

func testOnlineReport(t *testing.T, plain bool) {
	t.Helper()
	token, digest := credentials()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	lim := limiter.New()
	users := []api.UserInfo{{UID: 7, DeviceLimit: 1}}
	if err := lim.AddInboundLimiter("node", 0, &users, nil); err != nil {
		t.Fatal(err)
	}
	h := &originHandler{config: &ws.Config{Path: "/api/v1"}, digest: digest}
	if plain {
		h.proofs = &wsVerifier{key: pub}
	}
	h.accept = func(c stat.Connection) {
		defer c.Close()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		_, _, reject := lim.GetUserBucket("node", "node||7", c.RemoteAddr().(*net.TCPAddr).IP.String())
		if reject {
			t.Error("one client consumed multiple devices")
			return
		}
		var data [5]byte
		if _, err := io.ReadFull(c, data[:]); err != nil {
			t.Error(err)
			return
		}
		if _, err := c.Write(data[:]); err != nil {
			t.Error(err)
		}
	}
	s := httptest.NewUnstartedServer(h)
	s.Listener = &edgeListener{Listener: s.Listener}
	dialer := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	if plain {
		s.Start()
	} else {
		s.StartTLS()
		dialer.TLSClientConfig = &tls.Config{RootCAs: s.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}
	}
	defer s.Close()
	for i := 0; i < 3; i++ {
		header := http.Header{}
		header.Set("CF-Connecting-IP", "192.0.2.8")
		if plain {
			host := "node.example.com"
			if i != 0 {
				host += ":2082"
			}
			header.Set("Host", host)
			header.Set(proofHeader, signRequest(t, priv, host, "/api/v1", "192.0.2.8", time.Now().Unix()))
		} else {
			header.Set("X-Origin-Verify", token)
		}
		header.Set("X-Forwarded-For", "192.0.2.99")
		header.Set("Sec-WebSocket-Protocol", base64.RawURLEncoding.EncodeToString([]byte("he")))
		c, _, err := dialer.Dial("ws"+strings.TrimPrefix(s.URL, "http")+"/api/v1", header)
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if err = c.WriteMessage(websocket.BinaryMessage, []byte("llo")); err != nil {
			t.Fatal(err)
		}
		_, data, err := c.ReadMessage()
		c.Close()
		if err != nil || string(data) != "hello" {
			t.Fatalf("WebSocket early data: %q %v", data, err)
		}
	}
	online, err := lim.GetOnlineDevice("node")
	if err != nil || len(*online) != 1 {
		t.Fatalf("online count: %v %v", online, err)
	}
	var received atomic.Int32
	p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var report struct{ Data []sspanel.OnlineUser }
		if r.URL.Path != "/mod_mu/users/aliveip" || r.URL.Query().Get("node_id") != "15" || json.NewDecoder(r.Body).Decode(&report) != nil ||
			len(report.Data) != 1 || report.Data[0].UID != 7 || report.Data[0].IP != "192.0.2.8" {
			t.Error("unexpected online report")
		}
		received.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, "{\"ret\":1,\"data\":\"ok\"}")
	}))
	defer p.Close()
	backend := sspanel.New(&api.Config{APIHost: p.URL, NodeID: 15})
	if err := backend.ReportNodeOnlineUsers(online); err != nil || received.Load() != 1 {
		t.Fatalf("SSPanel-Metron report: %v", err)
	}
}
