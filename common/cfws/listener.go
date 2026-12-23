// WebSocket handshake adapted from Xray-core transport/internet/websocket/hub.go
// (a4a3dff5b20c), Mozilla Public License 2.0. Framing remains in Xray-core.
package cfws

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/xtls/xray-core/app/proxyman"
	"github.com/xtls/xray-core/common"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/transport/internet"
	xtls "github.com/xtls/xray-core/transport/internet/tls"
	ws "github.com/xtls/xray-core/transport/internet/websocket"
)

const protocol = "xrayr-cloudflare-wss"
const wsProtocol = "xrayr-cloudflare-ws"
const digestKey = "X-Origin-Verify-SHA256"
const publicKeyField = "X-XrayR-WS-Public-Key"

func init() {
	common.Must(internet.RegisterTransportListener(protocol, listen))
	common.Must(internet.RegisterTransportListener(wsProtocol, listen))
}

// Configure switches only this generated inbound to the authenticated listener.
// Keep the compiled WS path (including early data parsing) and Xray's TLS config.
func Configure(inbound *core.InboundHandlerConfig, digest string) error {
	return configureTransport(inbound, protocol, digestKey, digest)
}

// ConfigureWS is independent of the WSS token, including in dual-entry mode.
func ConfigureWS(inbound *core.InboundHandlerConfig, publicKey string) error {
	return configureTransport(inbound, wsProtocol, publicKeyField, publicKey)
}

func configureTransport(inbound *core.InboundHandlerConfig, transport, field, value string) error {
	raw, err := inbound.ReceiverSettings.GetInstance()
	if err != nil {
		return err
	}
	receiver, ok := raw.(*proxyman.ReceiverConfig)
	if !ok || receiver.StreamSettings == nil || receiver.StreamSettings.ProtocolName != "websocket" {
		return errors.New("expected a WebSocket inbound for Cloudflare")
	}
	stream := receiver.StreamSettings
	for _, ts := range stream.TransportSettings {
		if ts.ProtocolName != "websocket" {
			continue
		}
		typed, err := ts.GetTypedSettings()
		if err != nil {
			return err
		}
		settings, ok := typed.(*ws.Config)
		if !ok {
			break
		}
		// Private metadata for this inbound only. Never transmitted to a client.
		settings.Header = map[string]string{field: value}
		ts.Settings = serial.ToTypedMessage(settings)
		ts.ProtocolName = transport
		stream.ProtocolName = transport
		inbound.ReceiverSettings = serial.ToTypedMessage(receiver)
		return nil
	}
	return errors.New("missing Cloudflare WebSocket settings")
}

func listen(ctx context.Context, address xnet.Address, port xnet.Port, stream *internet.MemoryStreamConfig, accept internet.ConnHandler) (internet.Listener, error) {
	settings, ok := stream.ProtocolSettings.(*ws.Config)
	security := xtls.ConfigFromStreamSettings(stream)
	if !ok || settings == nil || port == 0 || stream.FinalMask != nil || settings.AcceptProxyProtocol || stream.SocketSettings.GetAcceptProxyProtocol() {
		return nil, errors.New("Cloudflare WebSocket requires direct TCP without PROXY protocol")
	}
	handler := &originHandler{config: settings, accept: accept}
	switch stream.ProtocolName {
	case protocol:
		if security == nil {
			return nil, errors.New("Cloudflare WSS requires TLS")
		}
		digest := settings.Header[digestKey]
		if err := ValidateDigest(digest); err != nil {
			return nil, err
		}
		if _, err := hex.Decode(handler.digest[:], []byte(digest)); err != nil {
			return nil, err
		}
	case wsProtocol:
		if stream.SecuritySettings != nil {
			return nil, errors.New("Cloudflare WS signing requires a plain WS listener")
		}
		key, err := parseWSPublicKey(settings.Header[publicKeyField])
		if err != nil {
			return nil, err
		}
		handler.proofs = &wsVerifier{key: key}
	default:
		return nil, errors.New("unknown Cloudflare WebSocket transport")
	}
	ln, err := internet.ListenSystem(ctx, &net.TCPAddr{IP: address.IP(), Port: int(port)}, stream.SocketSettings)
	if err != nil {
		return nil, err
	}
	if security != nil {
		tlsConfig := security.GetTLSConfig()
		tlsConfig.NextProtos = []string{"http/1.1"}
		ln = tls.NewListener(ln, tlsConfig)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 4 * time.Second, MaxHeaderBytes: 8192}
	go func() {
		if err := server.Serve(ln); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
			fmt.Printf("Cloudflare WebSocket listener stopped: %v\n", err)
		}
	}()
	return ln, nil
}

type originHandler struct {
	config *ws.Config
	accept internet.ConnHandler
	digest [sha256.Size]byte
	proofs *wsVerifier // only for non-TLS WS, never accepts the static token
}

var upgrade = websocket.Upgrader{
	ReadBufferSize: 4096, WriteBufferSize: 0, HandshakeTimeout: 4 * time.Second,
	CheckOrigin: func(*http.Request) bool { return true },
}

func (h *originHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if (r.TLS == nil) != (h.proofs != nil) || r.URL.Path != h.config.GetNormalizedPath() ||
		(h.config.Host != "" && !internet.IsValidHTTPHost(r.Host, h.config.Host)) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var early io.Reader
	reply := http.Header{}
	if protocol := r.Header.Get("Sec-WebSocket-Protocol"); protocol != "" {
		data, err := base64.RawURLEncoding.DecodeString(strings.NewReplacer("+", "-", "/", "_", "=", "").Replace(protocol))
		if err == nil && len(data) > 0 {
			early = bytes.NewReader(data)
			reply.Set("Sec-WebSocket-Protocol", protocol)
		}
	}
	conn, err := upgrade.Upgrade(w, r, reply)
	if err != nil {
		return
	}
	remote := conn.RemoteAddr()
	if h.proofs != nil {
		remote = h.proofs.clientAddress(remote, r, time.Now().Unix())
	} else {
		remote = clientAddress(remote, r.Header, h.digest)
	}
	h.accept(ws.NewConnection(conn, remote, early, h.config.HeartbeatPeriod))
}
