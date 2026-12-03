//go:build unit

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestAntigravityProfileDefaultsToHTTP1(t *testing.T) {
	svc := &httpUpstreamService{cfg: &config.Config{}}
	if mode := svc.resolveProtocolMode(service.HTTPUpstreamProfileAntigravity, "", nil); mode != upstreamProtocolModeAntigravityH1 {
		t.Fatalf("antigravity profile should default to HTTP/1.1, got %q", mode)
	}
	transport, err := buildUpstreamTransport(defaultPoolSettings(nil), nil, upstreamProtocolModeAntigravityH1)
	if err != nil {
		t.Fatal(err)
	}
	if transport.ForceAttemptHTTP2 || transport.TLSNextProto == nil || len(transport.TLSNextProto) != 0 {
		t.Fatal("antigravity HTTP/1.1 transport must not negotiate h2 (ALPN http/1.1 only)")
	}
	if transport.TLSClientConfig == nil || len(transport.TLSClientConfig.NextProtos) != 1 || transport.TLSClientConfig.NextProtos[0] != "http/1.1" {
		t.Fatal("antigravity transport must still advertise ALPN http/1.1 like the official client")
	}

	svc.cfg.Gateway.AntigravityUpstreamHTTP2 = true
	if mode := svc.resolveProtocolMode(service.HTTPUpstreamProfileAntigravity, "", nil); mode != upstreamProtocolModeLongStreamH2 {
		t.Fatalf("antigravity_upstream_http2 should opt into long-stream HTTP/2, got %q", mode)
	}
}
