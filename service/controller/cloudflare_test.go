package controller_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/XrayR-project/XrayR/api"
	"github.com/XrayR-project/XrayR/common/mylego"
	"github.com/XrayR-project/XrayR/panel"
	"github.com/XrayR-project/XrayR/service/controller"
	"github.com/spf13/viper"
	"github.com/xtls/xray-core/app/proxyman"
	"github.com/xtls/xray-core/transport/internet"
	ws "github.com/xtls/xray-core/transport/internet/websocket"
)

func workerPublicKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(pub)
}

func TestCloudflareNodeSelection(t *testing.T) {
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("test-only")))
	pub := workerPublicKey(t)
	v := viper.New()
	v.SetConfigType("yaml")
	yaml := fmt.Sprintf(`Nodes:
  - ControllerConfig:
      CloudflareOriginTokenSHA256: %q
  - ControllerConfig:
      CloudflareWSPublicKey: %q
  - ControllerConfig:
      ListenIP: 127.0.0.1
`, digest, pub)
	if err := v.ReadConfig(strings.NewReader(yaml)); err != nil {
		t.Fatal(err)
	}
	var parsed panel.Config
	if err := v.Unmarshal(&parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.NodesConfig) != 3 {
		t.Fatal("missing node configuration")
	}
	for i, want := range []struct{ hash, publicKey string }{{digest, ""}, {"", pub}, {"", ""}} {
		cfg := parsed.NodesConfig[i].ControllerConfig
		if cfg == nil || cfg.CloudflareOriginTokenSHA256 != want.hash || cfg.CloudflareWSPublicKey != want.publicKey {
			t.Fatalf("origin settings not isolated on node %d", i)
		}
	}
	cert, key, _ := testCertificate(t)
	for _, test := range []struct {
		name, hash, publicKey, network string
		tls, dual, proxy, reality      bool
		port                           uint32
		want                           string
	}{
		{name: "stock-plain", want: "websocket"},
		{name: "stock-plain-custom-port", port: 2082, want: "websocket"},
		{name: "stock-wss", tls: true, want: "websocket"},
		{name: "stock-proxy", tls: true, proxy: true, want: "websocket"},
		{name: "single-wss", hash: digest, tls: true, want: "xrayr-cloudflare-wss"},
		{name: "dual-ws", hash: digest, dual: true, want: "websocket"},
		{name: "dual-wss", hash: digest, tls: true, dual: true, want: "xrayr-cloudflare-wss"},
		{name: "single-ws", publicKey: pub, want: "xrayr-cloudflare-ws"},
		{name: "single-ws-custom-port", publicKey: pub, port: 2082, want: "xrayr-cloudflare-ws"},
		{name: "dual-signed-ws", publicKey: pub, dual: true, want: "xrayr-cloudflare-ws"},
		{name: "dual-stock-wss", publicKey: pub, dual: true, tls: true, want: "websocket"},
		{name: "both-ws", publicKey: pub, hash: digest, dual: true, port: 2082, want: "xrayr-cloudflare-ws"},
		{name: "both-wss", publicKey: pub, hash: digest, dual: true, tls: true, want: "xrayr-cloudflare-wss"},
		{name: "plain-only", hash: digest},
		{name: "bad-digest", hash: "incorrect", tls: true},
		{name: "proxy-conflict", hash: digest, tls: true, proxy: true},
		{name: "wss-only", publicKey: pub, tls: true},
		{name: "bad-key", publicKey: "incorrect"},
		{name: "ws-proxy-conflict", publicKey: pub, proxy: true},
		{name: "ws-reality-conflict", publicKey: pub, reality: true},
		{name: "non-websocket", publicKey: pub, network: "tcp"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := controller.Config{
				CloudflareOriginTokenSHA256: test.hash,
				CloudflareWSPublicKey:       test.publicKey,
				EnableProxyProtocol:         test.proxy,
				EnableREALITY:               test.reality,
			}
			if test.tls || test.dual {
				cfg.CertConfig = &mylego.CertConfig{CertMode: "file", CertFile: cert, KeyFile: key, CertDomain: "node.example.com"}
			}
			if test.dual {
				cfg.WSAdditionalTLSPort = 443
			}
			node := api.NodeInfo{NodeType: "Vless", TransportProtocol: "ws", Path: "/api/v1?ed=256", EnableTLS: test.tls, Port: 80}
			if test.network != "" {
				node.TransportProtocol = test.network
			}
			if test.tls {
				node.Port = 443
			} else if test.port != 0 {
				node.Port = test.port
			}
			built, err := controller.InboundBuilder(&cfg, &node, "node")
			if test.want == "" {
				if err == nil {
					t.Fatal("invalid origin configuration accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			settings, err := built.ReceiverSettings.GetInstance()
			if err != nil {
				t.Fatal(err)
			}
			receiver := settings.(*proxyman.ReceiverConfig)
			ports := receiver.GetPortList().GetRange()
			if len(ports) != 1 || ports[0].From != node.Port || ports[0].To != node.Port {
				t.Fatalf("changed listener port: %v, want %d", ports, node.Port)
			}
			stream, err := internet.ToMemoryStreamConfig(receiver.StreamSettings)
			if err != nil {
				t.Fatal(err)
			}
			wsConfig := stream.ProtocolSettings.(*ws.Config)
			if stream.ProtocolName != test.want || (stream.SecuritySettings != nil) != test.tls || wsConfig.GetNormalizedPath() != "/api/v1" || wsConfig.Ed != 256 || wsConfig.AcceptProxyProtocol != test.proxy {
				t.Fatalf("unexpected transport %s, TLS %v", stream.ProtocolName, stream.SecuritySettings != nil)
			}
		})
	}
}
