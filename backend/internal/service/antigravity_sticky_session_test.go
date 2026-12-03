//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

type stickyTTLRecordingCache struct {
	GatewayCache
	setTTL     map[string]time.Duration
	refreshTTL map[string]time.Duration
}

func (c *stickyTTLRecordingCache) SetSessionAccountID(_ context.Context, _ int64, sessionHash string, _ int64, ttl time.Duration) error {
	if c.setTTL == nil {
		c.setTTL = make(map[string]time.Duration)
	}
	c.setTTL[sessionHash] = ttl
	return nil
}

func (c *stickyTTLRecordingCache) RefreshSessionTTL(_ context.Context, _ int64, sessionHash string, ttl time.Duration) error {
	if c.refreshTTL == nil {
		c.refreshTTL = make(map[string]time.Duration)
	}
	c.refreshTTL[sessionHash] = ttl
	return nil
}

func TestAntigravityStickySessionTTLDefaultsTo24Hours(t *testing.T) {
	if got := antigravityStickySessionTTL(nil); got != 24*time.Hour {
		t.Fatalf("nil config TTL = %v, want 24h", got)
	}
	cfg := &config.Config{}
	if got := antigravityStickySessionTTL(cfg); got != 24*time.Hour {
		t.Fatalf("zero config TTL = %v, want 24h", got)
	}
	cfg.Gateway.AntigravityStickySessionTTLSeconds = 7200
	if got := antigravityStickySessionTTL(cfg); got != 2*time.Hour {
		t.Fatalf("configured TTL = %v, want 2h", got)
	}
}

func TestStickySessionTTLForPlatformOnlyExtendsAntigravity(t *testing.T) {
	cfg := &config.Config{}
	if got := stickySessionTTLForPlatform(cfg, PlatformAntigravity, time.Hour); got != 24*time.Hour {
		t.Fatalf("antigravity TTL = %v, want 24h", got)
	}
	for _, platform := range []string{PlatformAnthropic, PlatformGemini, PlatformOpenAI, ""} {
		if got := stickySessionTTLForPlatform(cfg, platform, time.Hour); got != time.Hour {
			t.Fatalf("%q TTL = %v, want fallback 1h", platform, got)
		}
	}
}

func TestBindStickySessionUsesAccountPlatformTTL(t *testing.T) {
	cache := &stickyTTLRecordingCache{}
	svc := &GatewayService{cache: cache, cfg: &config.Config{}}
	svc.rememberStickyAccountPlatform(&Account{ID: 11, Platform: PlatformAntigravity})
	svc.rememberStickyAccountPlatform(&Account{ID: 12, Platform: PlatformAnthropic})

	if err := svc.BindStickySession(context.Background(), nil, "ag-session", 11); err != nil {
		t.Fatalf("bind antigravity: %v", err)
	}
	if err := svc.BindStickySession(context.Background(), nil, "claude-session", 12); err != nil {
		t.Fatalf("bind anthropic: %v", err)
	}
	// 选号时没记下平台、又没有调度快照：保守回退通用 1h。
	if err := svc.BindStickySession(context.Background(), nil, "unknown-session", 13); err != nil {
		t.Fatalf("bind unknown: %v", err)
	}

	if got := cache.setTTL["ag-session"]; got != 24*time.Hour {
		t.Fatalf("antigravity binding TTL = %v, want 24h", got)
	}
	if got := cache.setTTL["claude-session"]; got != stickySessionTTL {
		t.Fatalf("anthropic binding TTL = %v, want %v", got, stickySessionTTL)
	}
	if got := cache.setTTL["unknown-session"]; got != stickySessionTTL {
		t.Fatalf("unknown account binding TTL = %v, want %v", got, stickySessionTTL)
	}
}

func TestStickySessionTTLForAccountRemembersPlatform(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.AntigravityStickySessionTTLSeconds = 3 * 3600
	svc := &GatewayService{cfg: cfg}
	if got := svc.stickySessionTTLForAccount(&Account{ID: 21, Platform: PlatformAntigravity}); got != 3*time.Hour {
		t.Fatalf("account TTL = %v, want 3h", got)
	}
	if got := svc.stickySessionTTLForAccountID(context.Background(), 21); got != 3*time.Hour {
		t.Fatalf("remembered account TTL = %v, want 3h", got)
	}
	if got := svc.stickySessionTTLForAccount(nil); got != stickySessionTTL {
		t.Fatalf("nil account TTL = %v, want %v", got, stickySessionTTL)
	}
}
