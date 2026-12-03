package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
)

// Antigravity 额度后台刷新与共享（对齐 Codex 的用量快照 + 自动停调）：
//
//   - 共享：每次成功的额度查询（后台刷新或管理员查看）都把余量快照写进 Redis（antigravity:quota:{id}），
//     各实例定时从 Redis 拉回进程内快照，选号时多实例看到同一份余量；
//   - 刷新：leader 实例按间隔（gateway.antigravity_quota_refresh_interval_seconds，默认 600s，0 关闭）
//     主动查询所有可调度的 Antigravity OAuth 账号，不再只在有人打开账号页时才刷新；
//   - 自动冷却：某个配额分组剩余为 0 且重置时间在未来时，按该分组的模型写入模型级限流（reason=quota_exhausted），
//     到重置时间自动恢复；提前恢复（升级、重置）时下一轮刷新看到余量回升会立即清掉这条冷却。
const (
	antigravityQuotaRefreshLeaderKey   = "antigravity:quota:refresh:leader"
	antigravityQuotaPullInterval       = time.Minute
	antigravityQuotaRefreshConcurrency = 4
	antigravityQuotaExhaustedReason    = "quota_exhausted"
	// antigravityQuotaRecoveredFraction 以上视为分组已恢复，可以清掉此前因耗尽写入的冷却。
	antigravityQuotaRecoveredFraction = 0.02
	antigravityQuotaMaxCooldown       = 8 * 24 * time.Hour
	defaultAntigravityQuotaRefresh    = 10 * time.Minute
)

// AntigravityQuotaHeadroomCache 是额度余量快照的热存储（Redis，多实例共享）。
type AntigravityQuotaHeadroomCache interface {
	SetAntigravityQuotaHeadroom(ctx context.Context, accountID int64, payload []byte, ttl time.Duration) error
	GetAntigravityQuotaHeadroom(ctx context.Context, accountIDs []int64) (map[int64][]byte, error)
	// 模型占位枚举（fetchAvailableModels 的 model 字段）全局一致，leader 刷新后共享给所有实例，
	// 生成请求的 labels.model_enum 依赖它。
	SetAntigravityModelEnums(ctx context.Context, payload []byte, ttl time.Duration) error
	GetAntigravityModelEnums(ctx context.Context) ([]byte, error)
	// 完整额度信息（账号列表的额度单元格）：一个实例查过上游后，其它实例在 TTL 内直接复用。
	SetAntigravityUsage(ctx context.Context, accountID int64, payload []byte, ttl time.Duration) error
	GetAntigravityUsage(ctx context.Context, accountID int64) ([]byte, error)
}

type sharedAntigravityUsage struct {
	FetchedAt time.Time  `json:"fetched_at"`
	Usage     *UsageInfo `json:"usage"`
}

// storeSharedAntigravityUsage 异步把一次成功的额度查询写进 Redis（TTL 与进程内缓存一致）。
func storeSharedAntigravityUsage(accountID int64, usage *UsageInfo, fetchedAt time.Time) {
	svc := antigravityQuotaHeadroomPublisher.Load()
	if svc == nil || svc.cache == nil || usage == nil || usage.Error != "" || usage.NeedsReauth {
		return
	}
	payload, err := json.Marshal(sharedAntigravityUsage{FetchedAt: fetchedAt, Usage: usage})
	if err != nil {
		return
	}
	ttl := antigravityCacheTTL(usage)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := svc.cache.SetAntigravityUsage(ctx, accountID, payload, ttl); err != nil {
			slog.Debug("antigravity_usage_share_failed", "account_id", accountID, "error", err)
		}
	}()
}

// loadSharedAntigravityUsage 读取其它实例共享的额度信息；返回值与查询时间，过期或缺失时 ok=false。
func loadSharedAntigravityUsage(ctx context.Context, accountID int64) (*UsageInfo, time.Time, bool) {
	svc := antigravityQuotaHeadroomPublisher.Load()
	if svc == nil || svc.cache == nil {
		return nil, time.Time{}, false
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	payload, err := svc.cache.GetAntigravityUsage(readCtx, accountID)
	if err != nil || len(payload) == 0 {
		return nil, time.Time{}, false
	}
	var shared sharedAntigravityUsage
	if err := json.Unmarshal(payload, &shared); err != nil || shared.Usage == nil {
		return nil, time.Time{}, false
	}
	if time.Since(shared.FetchedAt) >= antigravityCacheTTL(shared.Usage) {
		return nil, time.Time{}, false
	}
	return shared.Usage, shared.FetchedAt, true
}

// antigravityModelEnumsTTL 覆盖多个刷新周期；leader 每轮刷新都会续期。
const antigravityModelEnumsTTL = 24 * time.Hour

type antigravityQuotaHeadroomWire struct {
	ObservedAt time.Time                         `json:"observed_at"`
	Groups     []antigravityQuotaHeadroomWireGrp `json:"groups"`
}

type antigravityQuotaHeadroomWireGrp struct {
	Family    string    `json:"family,omitempty"`
	Models    []string  `json:"models,omitempty"`
	Remaining float64   `json:"remaining"`
	ResetAt   time.Time `json:"reset_at,omitzero"`
}

func encodeAntigravityQuotaHeadroom(snap *antigravityQuotaHeadroomSnapshot) ([]byte, error) {
	wire := antigravityQuotaHeadroomWire{ObservedAt: snap.observedAt, Groups: make([]antigravityQuotaHeadroomWireGrp, len(snap.groups))}
	for i, g := range snap.groups {
		wire.Groups[i] = antigravityQuotaHeadroomWireGrp{Family: g.family, Models: g.models, Remaining: g.remaining, ResetAt: g.resetAt}
	}
	return json.Marshal(wire)
}

func decodeAntigravityQuotaHeadroom(payload []byte) (*antigravityQuotaHeadroomSnapshot, error) {
	var wire antigravityQuotaHeadroomWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return nil, err
	}
	snap := &antigravityQuotaHeadroomSnapshot{observedAt: wire.ObservedAt, groups: make([]antigravityQuotaHeadroomGroup, len(wire.Groups))}
	for i, g := range wire.Groups {
		snap.groups[i] = antigravityQuotaHeadroomGroup{family: g.Family, models: g.Models, remaining: g.Remaining, resetAt: g.ResetAt}
	}
	return snap, nil
}

// antigravityQuotaHeadroomPublisher 由后台刷新服务启动时注入：每次记录快照后异步写 Redis。
var antigravityQuotaHeadroomPublisher atomic.Pointer[AntigravityQuotaRefreshService]

func publishAntigravityQuotaHeadroom(accountID int64, snap *antigravityQuotaHeadroomSnapshot) {
	svc := antigravityQuotaHeadroomPublisher.Load()
	if svc == nil || svc.cache == nil || snap == nil {
		return
	}
	payload, err := encodeAntigravityQuotaHeadroom(snap)
	if err != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := svc.cache.SetAntigravityQuotaHeadroom(ctx, accountID, payload, antigravityQuotaHeadroomMaxAge); err != nil {
			slog.Debug("antigravity_quota_headroom_publish_failed", "account_id", accountID, "error", err)
		}
	}()
}

// mergeAntigravityQuotaHeadroom 用更新的快照覆盖进程内快照（observedAt 更晚才覆盖）。
func mergeAntigravityQuotaHeadroom(accountID int64, snap *antigravityQuotaHeadroomSnapshot) {
	if accountID <= 0 || snap == nil {
		return
	}
	if value, ok := antigravityQuotaHeadroomRegistry.Load(accountID); ok {
		if current, ok := value.(*antigravityQuotaHeadroomSnapshot); ok && current != nil && !snap.observedAt.After(current.observedAt) {
			return
		}
	}
	antigravityQuotaHeadroomRegistry.Store(accountID, snap)
}

// AntigravityQuotaRefreshService 后台刷新 Antigravity 额度并在多实例间共享余量快照。
type AntigravityQuotaRefreshService struct {
	accountRepo  AccountRepository
	usageService *AccountUsageService
	gateway      *AntigravityGatewayService
	cache        AntigravityQuotaHeadroomCache
	lockCache    LeaderLockCache
	db           *sql.DB
	interval     time.Duration
	owner        string

	stopOnce sync.Once
	stop     chan struct{}
	wg       sync.WaitGroup
}

// antigravityQuotaRefreshInterval 解析 gateway.antigravity_quota_refresh_interval_seconds：负数关闭，0 用默认 10 分钟。
func antigravityQuotaRefreshInterval(cfg *config.Config) time.Duration {
	if cfg == nil {
		return defaultAntigravityQuotaRefresh
	}
	seconds := cfg.Gateway.AntigravityQuotaRefreshIntervalSeconds
	switch {
	case seconds < 0:
		return 0
	case seconds == 0:
		return defaultAntigravityQuotaRefresh
	default:
		return time.Duration(seconds) * time.Second
	}
}

// ProvideAntigravityQuotaRefreshService 创建并启动后台刷新服务。
func ProvideAntigravityQuotaRefreshService(
	accountRepo AccountRepository,
	usageService *AccountUsageService,
	gateway *AntigravityGatewayService,
	cache AntigravityQuotaHeadroomCache,
	lockCache LeaderLockCache,
	db *sql.DB,
	cfg *config.Config,
) *AntigravityQuotaRefreshService {
	// 全局默认客户端形态（cli / app）在启动时生效；账号可在 Extra 里单独覆盖。
	if cfg != nil {
		SetDefaultAntigravityClientProfile(cfg.Gateway.AntigravityClientProfile)
	}
	svc := &AntigravityQuotaRefreshService{
		accountRepo:  accountRepo,
		usageService: usageService,
		gateway:      gateway,
		cache:        cache,
		lockCache:    lockCache,
		db:           db,
		interval:     antigravityQuotaRefreshInterval(cfg),
		owner:        "ag-quota-" + strconv.FormatInt(time.Now().UnixNano(), 36),
		stop:         make(chan struct{}),
	}
	svc.Start()
	return svc
}

// Start 启动 Redis 拉取循环与（可选的）leader 刷新循环。
func (s *AntigravityQuotaRefreshService) Start() {
	if s == nil || s.accountRepo == nil {
		return
	}
	antigravityQuotaHeadroomPublisher.Store(s)
	if s.cache != nil {
		s.wg.Add(1)
		go s.loop(antigravityQuotaPullInterval, s.pullShared)
	}
	if s.interval > 0 && s.usageService != nil {
		s.wg.Add(1)
		go s.loop(s.interval, s.refreshAll)
	}
	s.wg.Add(1)
	go s.loop(antigravityStickyStatsInterval, logAntigravityStickyStats)
}

// antigravityStickyStatsInterval 是粘性命中率汇总日志的间隔。
const antigravityStickyStatsInterval = 5 * time.Minute

// logAntigravityStickyStats 打印粘性会话命中率与各迁移原因计数（自进程启动累计）。
func logAntigravityStickyStats(context.Context) {
	snap := SnapshotAntigravitySticky()
	if snap.Total == 0 {
		return
	}
	args := []any{"hit_rate", snap.HitRate, "hits", snap.Hits, "total", snap.Total}
	for reason, n := range snap.Counts {
		args = append(args, reason, n)
	}
	slog.Info("antigravity_sticky_stats", args...)
}

// Stop 停止后台循环。
func (s *AntigravityQuotaRefreshService) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		antigravityQuotaHeadroomPublisher.CompareAndSwap(s, nil)
		close(s.stop)
	})
	s.wg.Wait()
}

func (s *AntigravityQuotaRefreshService) loop(interval time.Duration, run func(context.Context)) {
	defer s.wg.Done()
	// 启动后错开一小段再跑第一轮，避开进程启动高峰。
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-timer.C:
			ctx, cancel := context.WithTimeout(context.Background(), interval)
			run(ctx)
			cancel()
			timer.Reset(interval)
		}
	}
}

func (s *AntigravityQuotaRefreshService) refreshableAccounts(ctx context.Context) []Account {
	accounts, err := s.accountRepo.ListByPlatform(ctx, PlatformAntigravity)
	if err != nil {
		slog.Warn("antigravity_quota_refresh_list_failed", "error", err)
		return nil
	}
	out := accounts[:0]
	for _, account := range accounts {
		if account.IsActive() && account.Schedulable && account.IsAntigravityOAuthOrSetupToken() {
			out = append(out, account)
		}
	}
	return out
}

// pullShared 从 Redis 拉回其它实例写入的余量快照。
func (s *AntigravityQuotaRefreshService) pullShared(ctx context.Context) {
	accounts := s.refreshableAccounts(ctx)
	if len(accounts) == 0 {
		return
	}
	ids := make([]int64, len(accounts))
	for i := range accounts {
		ids[i] = accounts[i].ID
	}
	payloads, err := s.cache.GetAntigravityQuotaHeadroom(ctx, ids)
	if err != nil {
		slog.Debug("antigravity_quota_headroom_pull_failed", "error", err)
		return
	}
	for id, payload := range payloads {
		if snap, err := decodeAntigravityQuotaHeadroom(payload); err == nil {
			mergeAntigravityQuotaHeadroom(id, snap)
		}
	}
	if raw, err := s.cache.GetAntigravityModelEnums(ctx); err == nil && len(raw) > 0 {
		var enums map[string]string
		if json.Unmarshal(raw, &enums) == nil {
			antigravity.MergeModelEnums(enums)
		}
	}
}

// refreshAll 由 leader 主动查询全部可调度账号的额度，并按耗尽 / 恢复调整模型级冷却。
func (s *AntigravityQuotaRefreshService) refreshAll(ctx context.Context) {
	release, ok := tryAcquireSingletonLeaderLock(ctx, s.lockCache, s.db, antigravityQuotaRefreshLeaderKey, s.owner, s.interval)
	if !ok {
		return
	}
	defer release()

	accounts := s.refreshableAccounts(ctx)
	sem := make(chan struct{}, antigravityQuotaRefreshConcurrency)
	var wg sync.WaitGroup
	for i := range accounts {
		account := accounts[i]
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-s.stop:
			wg.Wait()
			return
		case sem <- struct{}{}:
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			usage, err := s.usageService.getAntigravityUsage(ctx, &account, true)
			if err != nil || usage == nil {
				return
			}
			s.applyQuotaCooldowns(ctx, &account, usage, time.Now())
		}()
	}
	wg.Wait()
	s.publishModelEnums(ctx)
}

// publishModelEnums 把本实例观测到的模型占位枚举写进 Redis，供其它实例生成 labels。
func (s *AntigravityQuotaRefreshService) publishModelEnums(ctx context.Context) {
	if s.cache == nil {
		return
	}
	enums := antigravity.ModelEnumSnapshot()
	if len(enums) == 0 {
		return
	}
	payload, err := json.Marshal(enums)
	if err != nil {
		return
	}
	if err := s.cache.SetAntigravityModelEnums(ctx, payload, antigravityModelEnumsTTL); err != nil {
		slog.Debug("antigravity_model_enums_publish_failed", "error", err)
	}
}

// applyQuotaCooldowns 分组耗尽 → 写模型级冷却到重置时间；分组恢复 → 清掉此前因耗尽写入的冷却。
func (s *AntigravityQuotaRefreshService) applyQuotaCooldowns(ctx context.Context, account *Account, usage *UsageInfo, now time.Time) {
	if s.gateway == nil || account == nil || usage == nil || usage.Error != "" || usage.IsForbidden || usage.NeedsReauth {
		return
	}
	repo := s.gateway.accountRepo
	if repo == nil {
		return
	}
	for _, group := range usage.AntigravityQuotaGroups {
		resetAt, err := time.Parse(time.RFC3339, group.ResetTime)
		for _, model := range group.Models {
			if group.RemainingFraction <= 0 && err == nil && resetAt.After(now) && resetAt.Sub(now) <= antigravityQuotaMaxCooldown {
				s.gateway.setAntigravityModelRateLimits(ctx, repo, account, model, "[antigravity-quota-refresh]", 429, resetAt, false, antigravityQuotaExhaustedReason)
				continue
			}
			if group.RemainingFraction >= antigravityQuotaRecoveredFraction {
				s.clearExhaustedCooldown(ctx, repo, account, model)
			}
		}
	}
}

func (s *AntigravityQuotaRefreshService) clearExhaustedCooldown(ctx context.Context, repo AccountRepository, account *Account, model string) {
	for _, key := range antigravityModelRateLimitKeys(account, model) {
		if account.modelRateLimitReason(key) != antigravityQuotaExhaustedReason || account.modelRateLimitResetAt(key) == nil {
			continue
		}
		if err := repo.ClearModelRateLimit(ctx, account.ID, key); err != nil {
			slog.Warn("antigravity_quota_cooldown_clear_failed", "account_id", account.ID, "model", key, "error", err)
			continue
		}
		clearAccountModelRateLimitSnapshot(account, key)
		if s.gateway.schedulerSnapshot != nil {
			_ = s.gateway.schedulerSnapshot.UpdateAccountInCache(ctx, account)
		}
		slog.Info("antigravity_quota_cooldown_cleared", "account_id", account.ID, "model", key)
	}
}
