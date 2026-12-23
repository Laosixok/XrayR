package controller_test

import (
	"crypto/sha256"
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

func TestCloudflareNodeSelection(t *testing.T) {
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("test-only")))
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader("Nodes:\n  - ControllerConfig:\n      CloudflareOriginTokenSHA256: \"" + digest + "\"\n  - ControllerConfig:\n      ListenIP: 127.0.0.1\n")); err != nil {
		t.Fatal(err)
	}
	var parsed panel.Config
	if err := v.Unmarshal(&parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.NodesConfig) != 2 || parsed.NodesConfig[0].ControllerConfig.CloudflareOriginTokenSHA256 != digest || parsed.NodesConfig[1].ControllerConfig.CloudflareOriginTokenSHA256 != "" {
		t.Fatal("node configuration or isolation failure")
	}
	cert, key, _ := testCertificate(t)
	for _, test := range []struct {
		name, hash       string
		tls, dual, proxy bool
		want             string
	}{
		{"stock-plain", "", false, false, false, "websocket"},
		{"stock-wss", "", true, false, false, "websocket"},
		{"stock-proxy", "", true, false, true, "websocket"},
		{"single-wss", digest, true, false, false, "xrayr-cloudflare-wss"},
		{"dual-ws", digest, false, true, false, "websocket"},
		{"dual-wss", digest, true, true, false, "xrayr-cloudflare-wss"},
		{"plain-only", digest, false, false, false, ""},
		{"bad-digest", "incorrect", true, false, false, ""},
		{"proxy-conflict", digest, true, false, true, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := controller.Config{CertConfig: &mylego.CertConfig{CertMode: "file", CertFile: cert, KeyFile: key, CertDomain: "node.example.com"}, CloudflareOriginTokenSHA256: test.hash, EnableProxyProtocol: test.proxy}
			if test.dual {
				cfg.WSAdditionalTLSPort = 443
			}
			node := api.NodeInfo{NodeType: "Vless", TransportProtocol: "ws", Path: "/api/v1?ed=256", EnableTLS: test.tls, Port: 80}
			if test.tls {
				node.Port = 443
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
			stream, err := internet.ToMemoryStreamConfig(settings.(*proxyman.ReceiverConfig).StreamSettings)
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
