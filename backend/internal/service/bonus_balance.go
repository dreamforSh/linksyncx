package service

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

// 赠送余额的使用范围。
//
// 用户的通用余额（users.balance）任何渠道都可用；赠送余额按笔发放，每笔绑定一个范围，
// 只能在该范围内的消费中使用，可选到期时间。扣费时先扣请求所属范围内可用的赠送余额
// （先到期的先扣，不过期的最后扣），不足部分再扣通用余额。
const (
	BonusScopeChannel  = "channel"
	BonusScopeGroup    = "group"
	BonusScopePlatform = "platform"
)

// 赠送余额来源。
const (
	BonusSourceAdmin    = "admin"
	BonusSourceRedeem   = "redeem"
	BonusSourcePromo    = "promo"
	BonusSourceActivity = "activity"
)

// 赠送余额流水类型。
const (
	BonusLogGrant   = "grant"
	BonusLogConsume = "consume"
	BonusLogRevoke  = "revoke"
	BonusLogExpire  = "expire"
)

// 赠送余额状态（由字段推导，不落库）。
const (
	BonusStatusActive    = "active"
	BonusStatusExhausted = "exhausted"
	BonusStatusExpired   = "expired"
	BonusStatusRevoked   = "revoked"
)

// RedeemTypeBonusBalance 兑换为指定范围的赠送余额。
const RedeemTypeBonusBalance = "bonus_balance"

var (
	ErrBonusBalanceNotFound      = infraerrors.NotFound("BONUS_BALANCE_NOT_FOUND", "bonus balance not found")
	ErrBonusBalanceInvalidScope  = infraerrors.BadRequest("BONUS_BALANCE_INVALID_SCOPE", "invalid bonus balance scope")
	ErrBonusBalanceInvalidAmount = infraerrors.BadRequest("BONUS_BALANCE_INVALID_AMOUNT", "bonus balance amount must be a positive number")
	ErrBonusBalanceInvalidExpiry = infraerrors.BadRequest("BONUS_BALANCE_INVALID_EXPIRY", "bonus balance expiry must be in the future")
	ErrBonusBalanceNotRevocable  = infraerrors.Conflict("BONUS_BALANCE_NOT_REVOCABLE", "bonus balance has no remaining amount to revoke")
	ErrBonusScopeTargetNotFound  = infraerrors.BadRequest("BONUS_BALANCE_SCOPE_TARGET_NOT_FOUND", "bonus balance scope target does not exist")
)

// bonusMaxAmount 单笔赠送余额上限，与 NUMERIC(20,8) 的整数位留足余量。
const bonusMaxAmount = 1e9

// BonusScope 一笔赠送余额的使用范围。
type BonusScope struct {
	Type     string `json:"scope_type"`
	ID       int64  `json:"scope_id,omitempty"`
	Platform string `json:"platform,omitempty"`
}

// Normalize 去除空白并清理与范围类型无关的字段。
func (s BonusScope) Normalize() BonusScope {
	s.Type = strings.ToLower(strings.TrimSpace(s.Type))
	s.Platform = strings.ToLower(strings.TrimSpace(s.Platform))
	switch s.Type {
	case BonusScopeChannel, BonusScopeGroup:
		s.Platform = ""
	case BonusScopePlatform:
		s.ID = 0
	}
	return s
}

// Validate 校验范围字段组合（不校验目标是否存在）。
func (s BonusScope) Validate() error {
	switch s.Type {
	case BonusScopeChannel, BonusScopeGroup:
		if s.ID <= 0 {
			return ErrBonusBalanceInvalidScope
		}
	case BonusScopePlatform:
		if s.Platform == "" || !domain.IsGroupPlatform(s.Platform) {
			return ErrBonusBalanceInvalidScope
		}
	default:
		return ErrBonusBalanceInvalidScope
	}
	return nil
}

// BonusBalance 一笔赠送余额。
type BonusBalance struct {
	ID        int64
	UserID    int64
	Scope     BonusScope
	Amount    float64
	Remaining float64
	ExpiresAt *time.Time
	Source    string
	SourceRef string
	Notes     string
	CreatedBy *int64
	RevokedAt *time.Time
	ExpiredAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time

	// ScopeName 范围对象的展示名（渠道 / 分组名称，平台为平台标识），由服务层填充。
	ScopeName string
	// ScopeMissing 范围对象已不存在（渠道被删除 / 分组被删除）。
	ScopeMissing bool
}

// Status 返回当前状态。
func (b *BonusBalance) Status(now time.Time) string {
	if b == nil {
		return ""
	}
	if b.RevokedAt != nil && b.Remaining <= 0 {
		return BonusStatusRevoked
	}
	if b.ExpiredAt != nil || (b.ExpiresAt != nil && !b.ExpiresAt.After(now)) {
		return BonusStatusExpired
	}
	if b.Remaining <= 0 {
		return BonusStatusExhausted
	}
	return BonusStatusActive
}

// Usable 是否仍可用于扣费。
func (b *BonusBalance) Usable(now time.Time) bool {
	return b.Status(now) == BonusStatusActive
}

// BonusBalanceLog 赠送余额流水。
type BonusBalanceLog struct {
	ID             int64
	UserID         int64
	BonusBalanceID int64
	Type           string
	Amount         float64
	RemainingAfter float64
	RequestID      string
	APIKeyID       *int64
	OperatorID     *int64
	Notes          string
	CreatedAt      time.Time

	// 关联的赠送余额范围（列表查询时一并返回，便于展示）。
	Scope     BonusScope
	ScopeName string
}

// BonusGrantInput 发放一笔赠送余额。
type BonusGrantInput struct {
	UserID     int64
	Scope      BonusScope
	Amount     float64
	ExpiresAt  *time.Time
	Source     string
	SourceRef  string
	Notes      string
	OperatorID *int64
}

// BonusBalanceLogFilter 流水筛选。
type BonusBalanceLogFilter struct {
	BonusBalanceID int64
	Type           string
}

// BonusRequestKey 用量记录与消费流水的关联键。
type BonusRequestKey struct {
	RequestID string
	APIKeyID  int64
}

// BonusBalanceRepository 赠送余额存储。写方法支持从 ctx 取事务（兑换码 / 优惠码在自己的事务里发放）。
type BonusBalanceRepository interface {
	Grant(ctx context.Context, in *BonusGrantInput) (*BonusBalance, error)
	// Revoke 扣回 id 对应赠送余额的 amount（<=0 表示扣回全部剩余），返回更新后的记录与实际扣回金额。
	Revoke(ctx context.Context, userID, id int64, amount float64, operatorID *int64, notes string) (*BonusBalance, float64, error)
	GetByID(ctx context.Context, id int64) (*BonusBalance, error)
	ListByUser(ctx context.Context, userID int64) ([]BonusBalance, error)
	ListActiveByUser(ctx context.Context, userID int64) ([]BonusBalance, error)
	ListLogs(ctx context.Context, userID int64, filter BonusBalanceLogFilter, params pagination.PaginationParams) ([]BonusBalanceLog, *pagination.PaginationResult, error)
	// ExpireDue 把已到期但仍有剩余的赠送余额清零并写到期流水，返回受影响的用户。
	ExpireDue(ctx context.Context, limit int) ([]int64, error)
	SumConsumedByRequests(ctx context.Context, keys []BonusRequestKey) (map[BonusRequestKey]float64, error)
	SumActiveByUsers(ctx context.Context, userIDs []int64) (map[int64]float64, error)
}

// BonusRequestScope 一次请求的消费范围：所属渠道、分组与平台。
type BonusRequestScope struct {
	ChannelID int64
	GroupID   int64
	Platform  string
}

// IsZero 请求不属于任何可匹配的范围。
func (s BonusRequestScope) IsZero() bool {
	return s.ChannelID <= 0 && s.GroupID <= 0 && strings.TrimSpace(s.Platform) == ""
}

// Matches 判断一笔赠送余额的范围是否覆盖本次请求。
func (s BonusRequestScope) Matches(scope BonusScope) bool {
	switch scope.Type {
	case BonusScopeChannel:
		return s.ChannelID > 0 && scope.ID == s.ChannelID
	case BonusScopeGroup:
		return s.GroupID > 0 && scope.ID == s.GroupID
	case BonusScopePlatform:
		p := strings.ToLower(strings.TrimSpace(s.Platform))
		return p != "" && scope.Platform == p
	}
	return false
}

// BonusAllocationCandidate 扣费时可参与分配的一笔赠送余额（已在事务内加锁）。
type BonusAllocationCandidate struct {
	ID        int64
	Scope     BonusScope
	Remaining decimal.Decimal
	ExpiresAt *time.Time
}

// BonusAllocationRequest 一条需要分配的扣费。
type BonusAllocationRequest struct {
	Cost  decimal.Decimal
	Scope BonusRequestScope
}

// BonusAllocation 一次分配：从 BalanceID 扣 Amount 用于第 Request 条扣费，扣后剩余 RemainingAfter。
type BonusAllocation struct {
	Request        int
	BalanceID      int64
	Amount         decimal.Decimal
	RemainingAfter decimal.Decimal
}

// SortBonusAllocationCandidates 按扣费优先级排序：先到期的先扣，不过期的最后；同到期时间按 ID 升序。
func SortBonusAllocationCandidates(cands []BonusAllocationCandidate) {
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		switch {
		case a.ExpiresAt != nil && b.ExpiresAt != nil:
			if !a.ExpiresAt.Equal(*b.ExpiresAt) {
				return a.ExpiresAt.Before(*b.ExpiresAt)
			}
		case a.ExpiresAt != nil:
			return true
		case b.ExpiresAt != nil:
			return false
		}
		return a.ID < b.ID
	})
}

// AllocateBonusBalances 按请求顺序依次从匹配范围的赠送余额中扣费。
//
// cands 会被原地排序并扣减 Remaining；返回每条请求由赠送余额支付的金额与逐笔分配明细。
// 任何一笔的扣减都不超过其剩余额，因此不会产生负的赠送余额；请求金额不足的部分由调用方扣通用余额。
func AllocateBonusBalances(cands []BonusAllocationCandidate, reqs []BonusAllocationRequest) ([]decimal.Decimal, []BonusAllocation) {
	paid := make([]decimal.Decimal, len(reqs))
	if len(cands) == 0 || len(reqs) == 0 {
		return paid, nil
	}
	SortBonusAllocationCandidates(cands)
	var allocs []BonusAllocation
	for ri, req := range reqs {
		need := req.Cost
		if !need.IsPositive() || req.Scope.IsZero() {
			continue
		}
		for ci := range cands {
			if !need.IsPositive() {
				break
			}
			c := &cands[ci]
			if !c.Remaining.IsPositive() || !req.Scope.Matches(c.Scope) {
				continue
			}
			take := decimal.Min(need, c.Remaining)
			c.Remaining = c.Remaining.Sub(take)
			need = need.Sub(take)
			paid[ri] = paid[ri].Add(take)
			allocs = append(allocs, BonusAllocation{Request: ri, BalanceID: c.ID, Amount: take, RemainingAfter: c.Remaining})
		}
	}
	return paid, allocs
}

// ApplicableBonusTotal 汇总一组赠送余额中覆盖本次请求且仍可用的剩余额。
func ApplicableBonusTotal(balances []BonusBalance, scope BonusRequestScope, now time.Time) float64 {
	if scope.IsZero() {
		return 0
	}
	total := decimal.Zero
	for i := range balances {
		b := &balances[i]
		if !b.Usable(now) || !scope.Matches(b.Scope) {
			continue
		}
		total = total.Add(decimal.NewFromFloat(b.Remaining))
	}
	return total.InexactFloat64()
}

// validBonusAmount 金额必须为有限正数且不超过上限。
func validBonusAmount(v float64) bool {
	return v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) && v <= bonusMaxAmount
}

// BonusBalanceEligibility 供准入与计费使用的赠送余额查询能力（由 BonusBalanceService 实现）。
type BonusBalanceEligibility interface {
	// ApplicableBonusBalance 返回本次请求（分组 + 平台）可用的赠送余额合计。
	ApplicableBonusBalance(ctx context.Context, userID int64, group *Group, platform string) (float64, error)
	// ResolveBonusRequestScope 由分组、已解析的渠道 ID 与平台得到请求的消费范围。
	ResolveBonusRequestScope(ctx context.Context, group *Group, channelID int64, platform string) BonusRequestScope
	// InvalidateUserBonus 失效用户的赠送余额快照（发放、扣回、消费后调用）。
	InvalidateUserBonus(userID int64)
}

// PlatformFromGroup 返回分组平台；group 为 nil 时返回空串。
func PlatformFromGroup(group *Group) string {
	if group == nil {
		return ""
	}
	return group.Platform
}
