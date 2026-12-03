package service

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

const (
	// bonusSnapshotTTL 准入判断用的赠送余额快照有效期。快照只在通用余额不足时才读取，
	// 本实例内的发放 / 扣回 / 消费会立即失效它；其他实例最多滞后一个 TTL，期间最坏情况是
	// 多放行一次请求后由通用余额透支承担（与通用余额缓存的既有透支语义一致）。
	bonusSnapshotTTL = 10 * time.Second
	// bonusSnapshotMaxEntries 超过后清理过期快照，避免长时间运行后无界增长。
	bonusSnapshotMaxEntries = 20000

	bonusExpireInterval  = time.Minute
	bonusExpireBatchSize = 500
	bonusExpireTimeout   = 30 * time.Second
)

type bonusSnapshot struct {
	balances []BonusBalance
	loadedAt time.Time
}

// BonusBalanceService 管理渠道专用赠送余额：发放、扣回、查询、到期清理，并为准入与计费提供可用额度。
type BonusBalanceService struct {
	repo           BonusBalanceRepository
	channelService *ChannelService
	groupRepo      GroupRepository

	mu        sync.RWMutex
	snapshots map[int64]bonusSnapshot
	loadSF    singleflight.Group

	expiring atomic.Bool
	now      func() time.Time
}

// NewBonusBalanceService 创建服务。
func NewBonusBalanceService(repo BonusBalanceRepository, channelService *ChannelService, groupRepo GroupRepository) *BonusBalanceService {
	return &BonusBalanceService{
		repo:           repo,
		channelService: channelService,
		groupRepo:      groupRepo,
		snapshots:      make(map[int64]bonusSnapshot),
		now:            time.Now,
	}
}

var _ BonusBalanceEligibility = (*BonusBalanceService)(nil)

// ---------------------------------------------------------------------------
// 发放 / 扣回
// ---------------------------------------------------------------------------

// ValidateScope 校验范围格式与目标是否存在。
func (s *BonusBalanceService) ValidateScope(ctx context.Context, scope BonusScope) (BonusScope, error) {
	scope = scope.Normalize()
	if err := scope.Validate(); err != nil {
		return scope, err
	}
	switch scope.Type {
	case BonusScopeChannel:
		if s.channelService == nil {
			return scope, ErrBonusScopeTargetNotFound
		}
		if _, err := s.channelService.GetByID(ctx, scope.ID); err != nil {
			if errors.Is(err, ErrChannelNotFound) {
				return scope, ErrBonusScopeTargetNotFound
			}
			return scope, err
		}
	case BonusScopeGroup:
		if s.groupRepo == nil {
			return scope, ErrBonusScopeTargetNotFound
		}
		if _, err := s.groupRepo.GetByIDLite(ctx, scope.ID); err != nil {
			if errors.Is(err, ErrGroupNotFound) {
				return scope, ErrBonusScopeTargetNotFound
			}
			return scope, err
		}
	}
	return scope, nil
}

// Grant 发放一笔赠送余额。ctx 中带事务时在该事务内写入（兑换码 / 优惠码）。
func (s *BonusBalanceService) Grant(ctx context.Context, in BonusGrantInput) (*BonusBalance, error) {
	if !validBonusAmount(in.Amount) {
		return nil, ErrBonusBalanceInvalidAmount
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(s.now()) {
		return nil, ErrBonusBalanceInvalidExpiry
	}
	scope, err := s.ValidateScope(ctx, in.Scope)
	if err != nil {
		return nil, err
	}
	in.Scope = scope
	b, err := s.repo.Grant(ctx, &in)
	if err != nil {
		return nil, err
	}
	s.InvalidateUserBonus(in.UserID)
	s.fillScopeNames(ctx, []*BonusBalance{b})
	return b, nil
}

// Revoke 扣回赠送余额；amount <= 0 表示扣回全部剩余。
func (s *BonusBalanceService) Revoke(ctx context.Context, userID, id int64, amount float64, operatorID *int64, notes string) (*BonusBalance, float64, error) {
	if amount < 0 || (amount > 0 && !validBonusAmount(amount)) {
		return nil, 0, ErrBonusBalanceInvalidAmount
	}
	b, revoked, err := s.repo.Revoke(ctx, userID, id, amount, operatorID, notes)
	if err != nil {
		return nil, 0, err
	}
	s.InvalidateUserBonus(userID)
	s.fillScopeNames(ctx, []*BonusBalance{b})
	return b, revoked, nil
}

// ---------------------------------------------------------------------------
// 查询
// ---------------------------------------------------------------------------

// BonusBalanceScopeSummary 某一范围下的可用赠送余额汇总。
type BonusBalanceScopeSummary struct {
	Scope        BonusScope
	ScopeName    string
	ScopeMissing bool
	Remaining    float64
	Count        int
	// NextExpiresAt 该范围内最早到期的一笔（全部不过期时为 nil）。
	NextExpiresAt *time.Time
}

// BonusBalanceOverview 用户赠送余额总览。
type BonusBalanceOverview struct {
	TotalRemaining float64
	Scopes         []BonusBalanceScopeSummary
	Balances       []BonusBalance
}

// ListByUser 返回用户的全部赠送余额（含已用完 / 到期 / 扣回），已填充范围名称。
func (s *BonusBalanceService) ListByUser(ctx context.Context, userID int64) ([]BonusBalance, error) {
	list, err := s.repo.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	ptrs := make([]*BonusBalance, len(list))
	for i := range list {
		ptrs[i] = &list[i]
	}
	s.fillScopeNames(ctx, ptrs)
	return list, nil
}

// Overview 汇总用户当前可用的赠送余额（按范围分组），并附带全部记录。
func (s *BonusBalanceService) Overview(ctx context.Context, userID int64) (*BonusBalanceOverview, error) {
	list, err := s.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return buildBonusBalanceOverview(list, s.now()), nil
}

func buildBonusBalanceOverview(list []BonusBalance, now time.Time) *BonusBalanceOverview {
	out := &BonusBalanceOverview{Balances: list, Scopes: []BonusBalanceScopeSummary{}}
	idx := map[BonusScope]int{}
	for i := range list {
		b := &list[i]
		if !b.Usable(now) {
			continue
		}
		pos, ok := idx[b.Scope]
		if !ok {
			pos = len(out.Scopes)
			idx[b.Scope] = pos
			out.Scopes = append(out.Scopes, BonusBalanceScopeSummary{Scope: b.Scope, ScopeName: b.ScopeName, ScopeMissing: b.ScopeMissing})
		}
		sum := &out.Scopes[pos]
		sum.Remaining = QuantizeUsageBillingAmount(sum.Remaining + b.Remaining)
		sum.Count++
		if b.ExpiresAt != nil && (sum.NextExpiresAt == nil || b.ExpiresAt.Before(*sum.NextExpiresAt)) {
			t := *b.ExpiresAt
			sum.NextExpiresAt = &t
		}
		out.TotalRemaining = QuantizeUsageBillingAmount(out.TotalRemaining + b.Remaining)
	}
	sort.SliceStable(out.Scopes, func(i, j int) bool { return out.Scopes[i].Remaining > out.Scopes[j].Remaining })
	return out
}

// ListLogs 分页查询流水，已填充范围名称。
func (s *BonusBalanceService) ListLogs(ctx context.Context, userID int64, filter BonusBalanceLogFilter, params pagination.PaginationParams) ([]BonusBalanceLog, *pagination.PaginationResult, error) {
	logs, page, err := s.repo.ListLogs(ctx, userID, filter, params)
	if err != nil {
		return nil, nil, err
	}
	names := s.scopeNames(ctx, func(yield func(BonusScope)) {
		for i := range logs {
			yield(logs[i].Scope)
		}
	})
	for i := range logs {
		logs[i].ScopeName = names[logs[i].Scope].name
	}
	return logs, page, nil
}

// SumActiveByUsers 批量汇总用户当前可用的赠送余额（管理端用户列表）。
func (s *BonusBalanceService) SumActiveByUsers(ctx context.Context, userIDs []int64) map[int64]float64 {
	out, err := s.repo.SumActiveByUsers(ctx, userIDs)
	if err != nil {
		logger.LegacyPrintf("service.bonus_balance", "Warning: sum active bonus balances failed: %v", err)
		return map[int64]float64{}
	}
	return out
}

// AnnotateUsageLogs 为用量记录填充本次请求由赠送余额支付的金额（BonusCost）。
func (s *BonusBalanceService) AnnotateUsageLogs(ctx context.Context, logs []UsageLog) {
	if s == nil || len(logs) == 0 {
		return
	}
	keys := make([]BonusRequestKey, 0, len(logs))
	for i := range logs {
		if logs[i].BillingType == BillingTypeBalance && logs[i].ActualCost > 0 && logs[i].RequestID != "" {
			keys = append(keys, BonusRequestKey{RequestID: logs[i].RequestID, APIKeyID: logs[i].APIKeyID})
		}
	}
	if len(keys) == 0 {
		return
	}
	sums, err := s.repo.SumConsumedByRequests(ctx, keys)
	if err != nil {
		logger.LegacyPrintf("service.bonus_balance", "Warning: annotate usage bonus cost failed: %v", err)
		return
	}
	for i := range logs {
		if v, ok := sums[BonusRequestKey{RequestID: logs[i].RequestID, APIKeyID: logs[i].APIKeyID}]; ok && v > 0 {
			cost := v
			logs[i].BonusCost = &cost
		}
	}
}

type bonusScopeName struct {
	name    string
	missing bool
}

// scopeNames 解析一组范围的展示名称：渠道取渠道缓存，分组逐个查询（数量很少），平台即标识本身。
func (s *BonusBalanceService) scopeNames(ctx context.Context, each func(yield func(BonusScope))) map[BonusScope]bonusScopeName {
	out := map[BonusScope]bonusScopeName{}
	var channelIDs []int64
	groupIDs := map[int64]struct{}{}
	each(func(sc BonusScope) {
		if _, ok := out[sc]; ok {
			return
		}
		switch sc.Type {
		case BonusScopeChannel:
			channelIDs = append(channelIDs, sc.ID)
			out[sc] = bonusScopeName{}
		case BonusScopeGroup:
			groupIDs[sc.ID] = struct{}{}
			out[sc] = bonusScopeName{}
		case BonusScopePlatform:
			out[sc] = bonusScopeName{name: sc.Platform}
		}
	})
	var channelNames map[int64]string
	if s.channelService != nil && len(channelIDs) > 0 {
		channelNames = s.channelService.ChannelNamesByIDs(ctx, channelIDs)
	}
	groupNames := map[int64]string{}
	for id := range groupIDs {
		if s.groupRepo == nil {
			break
		}
		if g, err := s.groupRepo.GetByIDLite(ctx, id); err == nil && g != nil {
			groupNames[id] = g.Name
		}
	}
	for sc := range out {
		switch sc.Type {
		case BonusScopeChannel:
			if name, ok := channelNames[sc.ID]; ok {
				out[sc] = bonusScopeName{name: name}
			} else {
				out[sc] = bonusScopeName{name: "#" + strconv.FormatInt(sc.ID, 10), missing: true}
			}
		case BonusScopeGroup:
			if name, ok := groupNames[sc.ID]; ok {
				out[sc] = bonusScopeName{name: name}
			} else {
				out[sc] = bonusScopeName{name: "#" + strconv.FormatInt(sc.ID, 10), missing: true}
			}
		}
	}
	return out
}

func (s *BonusBalanceService) fillScopeNames(ctx context.Context, list []*BonusBalance) {
	names := s.scopeNames(ctx, func(yield func(BonusScope)) {
		for _, b := range list {
			if b != nil {
				yield(b.Scope)
			}
		}
	})
	for _, b := range list {
		if b == nil {
			continue
		}
		n := names[b.Scope]
		b.ScopeName = n.name
		b.ScopeMissing = n.missing
	}
}

// ---------------------------------------------------------------------------
// 准入与计费
// ---------------------------------------------------------------------------

// ResolveBonusRequestScope 实现 BonusBalanceEligibility。
func (s *BonusBalanceService) ResolveBonusRequestScope(ctx context.Context, group *Group, channelID int64, platform string) BonusRequestScope {
	scope := BonusRequestScope{ChannelID: channelID, Platform: platform}
	if group != nil {
		scope.GroupID = group.ID
		if scope.Platform == "" {
			scope.Platform = group.Platform
		}
		if scope.ChannelID <= 0 && s != nil && s.channelService != nil {
			scope.ChannelID = s.channelService.ChannelIDForGroup(ctx, group.ID)
		}
	}
	return scope
}

// ApplicableBonusBalance 实现 BonusBalanceEligibility：返回本次请求可用的赠送余额合计。
func (s *BonusBalanceService) ApplicableBonusBalance(ctx context.Context, userID int64, group *Group, platform string) (float64, error) {
	if s == nil || userID <= 0 {
		return 0, nil
	}
	scope := s.ResolveBonusRequestScope(ctx, group, 0, platform)
	if scope.IsZero() {
		return 0, nil
	}
	balances, err := s.activeSnapshot(ctx, userID)
	if err != nil {
		return 0, err
	}
	return ApplicableBonusTotal(balances, scope, s.now()), nil
}

// InvalidateUserBonus 实现 BonusBalanceEligibility。
func (s *BonusBalanceService) InvalidateUserBonus(userID int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	delete(s.snapshots, userID)
	s.mu.Unlock()
}

func (s *BonusBalanceService) activeSnapshot(ctx context.Context, userID int64) ([]BonusBalance, error) {
	now := s.now()
	s.mu.RLock()
	snap, ok := s.snapshots[userID]
	s.mu.RUnlock()
	if ok && now.Sub(snap.loadedAt) < bonusSnapshotTTL {
		return snap.balances, nil
	}
	v, err, _ := s.loadSF.Do(strconv.FormatInt(userID, 10), func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		list, err := s.repo.ListActiveByUser(loadCtx, userID)
		if err != nil {
			return nil, err
		}
		s.storeSnapshot(userID, list, now)
		return list, nil
	})
	if err != nil {
		return nil, err
	}
	list, _ := v.([]BonusBalance)
	return list, nil
}

func (s *BonusBalanceService) storeSnapshot(userID int64, list []BonusBalance, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.snapshots) >= bonusSnapshotMaxEntries {
		for id, snap := range s.snapshots {
			if now.Sub(snap.loadedAt) >= bonusSnapshotTTL {
				delete(s.snapshots, id)
			}
		}
	}
	s.snapshots[userID] = bonusSnapshot{balances: list, loadedAt: now}
}

// ---------------------------------------------------------------------------
// 到期清理
// ---------------------------------------------------------------------------

// ExpireDue 处理一批已到期的赠送余额，返回处理的用户数。
func (s *BonusBalanceService) ExpireDue(ctx context.Context) (int, error) {
	users, err := s.repo.ExpireDue(ctx, bonusExpireBatchSize)
	if err != nil {
		return 0, err
	}
	for _, id := range users {
		s.InvalidateUserBonus(id)
	}
	return len(users), nil
}

// StartExpiryLoop 每分钟清理一次到期的赠送余额（多实例并发执行安全：SKIP LOCKED + 单行原子清零）。
func (s *BonusBalanceService) StartExpiryLoop(tw *TimingWheelService) {
	if s == nil || tw == nil {
		return
	}
	tw.ScheduleRecurring("bonus_balance_expire", bonusExpireInterval, func() {
		if !s.expiring.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer s.expiring.Store(false)
			ctx, cancel := context.WithTimeout(context.Background(), bonusExpireTimeout)
			defer cancel()
			if _, err := s.ExpireDue(ctx); err != nil {
				logger.LegacyPrintf("service.bonus_balance", "Warning: expire bonus balances failed: %v", err)
			}
		}()
	})
}
