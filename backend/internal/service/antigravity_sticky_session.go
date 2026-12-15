package service

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/tidwall/gjson"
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

// Antigravity 粘性会话命中率统计（进程内计数，后台每 5 分钟打一条汇总日志，并可通过快照读取）。
//
//	hit / hit_wait                      命中绑定账号（直接拿到槽位 / 排队等待）
//	clear_unschedulable                 绑定账号不可调度或模型限流，清掉绑定后迁移
//	clear_escape_error_rate / _ttft     粘性逃逸：绑定账号持续不健康
//	miss_gate_check / miss_session_limit 绑定账号本次不满足条件（不清绑定）
//	miss_not_in_group / excluded        绑定账号不在本分组 / 已在本请求失败
//	no_binding                          会话还没有绑定（首个请求或 TTL 过期）
var antigravityStickyCounters sync.Map // reason -> *atomic.Int64

func recordAntigravitySticky(account *Account, groupPlatform, reason string) {
	if (account == nil || account.Platform != PlatformAntigravity) && groupPlatform != PlatformAntigravity {
		return
	}
	value, _ := antigravityStickyCounters.LoadOrStore(reason, new(atomic.Int64))
	if counter, ok := value.(*atomic.Int64); ok {
		counter.Add(1)
	}
}

// AntigravityStickySnapshot 是粘性会话统计快照。
type AntigravityStickySnapshot struct {
	Counts  map[string]int64 `json:"counts"`
	Hits    int64            `json:"hits"`
	Total   int64            `json:"total"`
	HitRate float64          `json:"hit_rate"`
}

// SnapshotAntigravitySticky 返回自进程启动以来的粘性会话统计。
func SnapshotAntigravitySticky() AntigravityStickySnapshot {
	snap := AntigravityStickySnapshot{Counts: map[string]int64{}}
	antigravityStickyCounters.Range(func(k, v any) bool {
		reason, _ := k.(string)
		counter, ok := v.(*atomic.Int64)
		if !ok {
			return true
		}
		n := counter.Load()
		snap.Counts[reason] = n
		snap.Total += n
		if reason == "hit" || reason == "hit_wait" {
			snap.Hits += n
		}
		return true
	})
	if snap.Total > 0 {
		snap.HitRate = float64(snap.Hits) / float64(snap.Total)
	}
	return snap
}

// Use the explicit prompt cache key or first user turn, scoped by API key.
// In particular, never include later assistant output or rolling cache_control
// markers. Iterate the parsed JSON view only as far as the first user message.
func (s *GatewayService) antigravityPromptSessionHash(parsed *ParsedRequest) string {
	if parsed.SessionContext == nil || parsed.SessionContext.APIKeyID <= 0 {
		return ""
	}
	keyID := parsed.SessionContext.APIKeyID
	if parsed.bodyIndex != nil {
		if key := parsed.bodyIndex.get("prompt_cache_key"); key.Type == gjson.String {
			if id := sanitizeSessionID(key.String()); id != "" {
				return "agp:" + clientSessionHash(&SessionContext{APIKeyID: keyID, ClientSessionID: id})
			}
		}
	}
	var anchor strings.Builder
	if raw := parsed.MessagesRaw(); len(raw) != 0 {
		parseRawJSONView(raw).ForEach(func(_, msg gjson.Result) bool {
			if msg.Get("role").String() != "user" {
				return true
			}
			appendResponsesContentText(&anchor, msg.Get("content"))
			return false
		})
	} else {
		appendResponsesSessionAnchorFromRaw(&anchor, parsed.InputRaw())
	}
	if anchor.Len() == 0 {
		return ""
	}
	return "ag1:" + strconv.FormatInt(keyID, 10) + ":" + s.hashContent(anchor.String())
}
