package service

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// defaultAntigravityStickySessionTTL 是 Antigravity 账号粘性会话的默认 TTL。
// 与 Codex 的会话粘连同一机制（sticky_session:{group}:{hash}），但时长放宽到 24 小时：
// 同一会话一天内固定命中同一账号，对上游呈现稳定的「同一台设备、同一个用户」，
// 账号不可调度（限流、模型冷却、禁用等）时由调度层清掉绑定再迁移。
const defaultAntigravityStickySessionTTL = 24 * time.Hour

// antigravityStickySessionTTL 解析 gateway.antigravity_sticky_session_ttl_seconds，未配置或非正数时回退 24h。
func antigravityStickySessionTTL(cfg *config.Config) time.Duration {
	if cfg != nil && cfg.Gateway.AntigravityStickySessionTTLSeconds > 0 {
		return time.Duration(cfg.Gateway.AntigravityStickySessionTTLSeconds) * time.Second
	}
	return defaultAntigravityStickySessionTTL
}

// stickySessionTTLForPlatform 按绑定账号的平台选择粘性 TTL：Antigravity 用 24h（可配置），其余沿用 fallback。
// 混合调度下 anthropic / gemini 分组也可能绑定到 Antigravity 账号，所以按账号平台而非分组平台判断。
func stickySessionTTLForPlatform(cfg *config.Config, platform string, fallback time.Duration) time.Duration {
	if platform == PlatformAntigravity {
		return antigravityStickySessionTTL(cfg)
	}
	return fallback
}

// stickySessionTTLForAccount 返回绑定到该账号时应使用的通用网关粘性 TTL。
func (s *GatewayService) stickySessionTTLForAccount(account *Account) time.Duration {
	if account == nil {
		return stickySessionTTL
	}
	s.rememberStickyAccountPlatform(account)
	return stickySessionTTLForPlatform(s.cfg, account.Platform, stickySessionTTL)
}

// rememberStickyAccountPlatform 记录账号平台，供只拿到账号 ID 的绑定入口（handler 侧的 BindStickySession*）
// 选择 TTL，避免每次绑定都回查一次调度快照。账号平台创建后不可变，进程内缓存不会过期失真。
func (s *GatewayService) rememberStickyAccountPlatform(account *Account) {
	if s == nil || account == nil || account.ID <= 0 || account.Platform == "" {
		return
	}
	s.stickyPlatforms.Store(account.ID, account.Platform)
}

// stickySessionTTLForAccountID 按账号 ID 选择粘性 TTL：优先用选号时记下的平台，缺失时回查调度快照。
func (s *GatewayService) stickySessionTTLForAccountID(ctx context.Context, accountID int64) time.Duration {
	if s == nil || accountID <= 0 {
		return stickySessionTTL
	}
	if value, ok := s.stickyPlatforms.Load(accountID); ok {
		platform, _ := value.(string)
		return stickySessionTTLForPlatform(s.cfg, platform, stickySessionTTL)
	}
	if s.schedulerSnapshot == nil {
		return stickySessionTTL
	}
	account, err := s.schedulerSnapshot.GetAccount(ctx, accountID)
	if err != nil || account == nil {
		return stickySessionTTL
	}
	return s.stickySessionTTLForAccount(account)
}
