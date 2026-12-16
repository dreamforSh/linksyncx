//go:build unit

package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestAllocateBonusBalances_EarliestExpiryFirstAndNoExpiryLast(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	channel := BonusScope{Type: BonusScopeChannel, ID: 7}
	cands := []BonusAllocationCandidate{
		{ID: 1, Scope: channel, Remaining: dec("5")},                                              // 不过期，最后扣
		{ID: 2, Scope: channel, Remaining: dec("1"), ExpiresAt: timePtr(now.Add(48 * time.Hour))}, // 第二
		{ID: 3, Scope: channel, Remaining: dec("2"), ExpiresAt: timePtr(now.Add(time.Hour))},      // 最先到期
	}
	paid, allocs := AllocateBonusBalances(cands, []BonusAllocationRequest{
		{Cost: dec("3.5"), Scope: BonusRequestScope{ChannelID: 7}},
	})
	require.True(t, paid[0].Equal(dec("3.5")))
	require.Len(t, allocs, 3)
	require.Equal(t, int64(3), allocs[0].BalanceID)
	require.True(t, allocs[0].Amount.Equal(dec("2")))
	require.True(t, allocs[0].RemainingAfter.IsZero())
	require.Equal(t, int64(2), allocs[1].BalanceID)
	require.True(t, allocs[1].Amount.Equal(dec("1")))
	require.Equal(t, int64(1), allocs[2].BalanceID)
	require.True(t, allocs[2].Amount.Equal(dec("0.5")))
	require.True(t, allocs[2].RemainingAfter.Equal(dec("4.5")))
}

func TestAllocateBonusBalances_SameExpiryOrdersByID(t *testing.T) {
	exp := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	scope := BonusScope{Type: BonusScopeGroup, ID: 3}
	cands := []BonusAllocationCandidate{
		{ID: 9, Scope: scope, Remaining: dec("1"), ExpiresAt: timePtr(exp)},
		{ID: 4, Scope: scope, Remaining: dec("1"), ExpiresAt: timePtr(exp)},
	}
	_, allocs := AllocateBonusBalances(cands, []BonusAllocationRequest{{Cost: dec("1"), Scope: BonusRequestScope{GroupID: 3}}})
	require.Len(t, allocs, 1)
	require.Equal(t, int64(4), allocs[0].BalanceID)
}

func TestAllocateBonusBalances_OnlyMatchingScopeAndInsufficientRemainder(t *testing.T) {
	cands := []BonusAllocationCandidate{
		{ID: 1, Scope: BonusScope{Type: BonusScopeChannel, ID: 8}, Remaining: dec("100")}, // 其他渠道
		{ID: 2, Scope: BonusScope{Type: BonusScopePlatform, Platform: "openai"}, Remaining: dec("0.3")},
		{ID: 3, Scope: BonusScope{Type: BonusScopeGroup, ID: 5}, Remaining: dec("0.2")},
	}
	paid, allocs := AllocateBonusBalances(cands, []BonusAllocationRequest{
		{Cost: dec("1"), Scope: BonusRequestScope{ChannelID: 7, GroupID: 5, Platform: "openai"}},
	})
	// 只能用平台和分组两笔，共 0.5；剩余 0.5 由调用方扣通用余额
	require.True(t, paid[0].Equal(dec("0.5")), paid[0].String())
	require.Len(t, allocs, 2)
	for _, c := range cands {
		require.False(t, c.Remaining.IsNegative())
	}
	require.Equal(t, int64(1), cands[0].ID)
	require.True(t, cands[0].Remaining.Equal(dec("100")), "other channel's bonus must stay untouched")
}

func TestAllocateBonusBalances_SequentialRequestsShareBalances(t *testing.T) {
	scope := BonusScope{Type: BonusScopeChannel, ID: 1}
	cands := []BonusAllocationCandidate{{ID: 1, Scope: scope, Remaining: dec("1")}}
	reqScope := BonusRequestScope{ChannelID: 1}
	paid, allocs := AllocateBonusBalances(cands, []BonusAllocationRequest{
		{Cost: dec("0.6"), Scope: reqScope},
		{Cost: dec("0"), Scope: reqScope},
		{Cost: dec("0.6"), Scope: reqScope},
		{Cost: dec("0.6"), Scope: BonusRequestScope{}}, // 无范围
	})
	require.True(t, paid[0].Equal(dec("0.6")))
	require.True(t, paid[1].IsZero())
	require.True(t, paid[2].Equal(dec("0.4")))
	require.True(t, paid[3].IsZero())
	require.Len(t, allocs, 2)
	require.True(t, allocs[1].RemainingAfter.IsZero())
}

func TestBonusRequestScopeMatches(t *testing.T) {
	scope := BonusRequestScope{ChannelID: 2, GroupID: 3, Platform: "Anthropic"}
	require.True(t, scope.Matches(BonusScope{Type: BonusScopeChannel, ID: 2}))
	require.False(t, scope.Matches(BonusScope{Type: BonusScopeChannel, ID: 3}))
	require.True(t, scope.Matches(BonusScope{Type: BonusScopeGroup, ID: 3}))
	require.True(t, scope.Matches(BonusScope{Type: BonusScopePlatform, Platform: "anthropic"}))
	require.False(t, BonusRequestScope{}.Matches(BonusScope{Type: BonusScopeChannel, ID: 0}))
	require.False(t, BonusRequestScope{GroupID: 3}.Matches(BonusScope{Type: BonusScopeChannel, ID: 3}))
}

func TestBonusScopeValidate(t *testing.T) {
	require.NoError(t, BonusScope{Type: "channel", ID: 1}.Normalize().Validate())
	require.NoError(t, BonusScope{Type: " Platform ", Platform: "OpenAI"}.Normalize().Validate())
	require.Error(t, BonusScope{Type: "channel"}.Normalize().Validate())
	require.Error(t, BonusScope{Type: "platform", Platform: "not-a-platform"}.Normalize().Validate())
	require.Error(t, BonusScope{Type: "account", ID: 1}.Normalize().Validate())
	// 平台范围忽略 ID，渠道范围忽略平台
	n := BonusScope{Type: "platform", ID: 5, Platform: "gemini"}.Normalize()
	require.Zero(t, n.ID)
	n = BonusScope{Type: "group", ID: 5, Platform: "gemini"}.Normalize()
	require.Empty(t, n.Platform)
}

func TestBonusBalanceStatusAndApplicableTotal(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	scope := BonusScope{Type: BonusScopeChannel, ID: 1}
	list := []BonusBalance{
		{ID: 1, Scope: scope, Amount: 5, Remaining: 2},
		{ID: 2, Scope: scope, Amount: 5, Remaining: 3, ExpiresAt: timePtr(now.Add(-time.Minute))}, // 已到期未清理
		{ID: 3, Scope: scope, Amount: 5, Remaining: 0},
		{ID: 4, Scope: scope, Amount: 5, Remaining: 0, RevokedAt: timePtr(now)},
		{ID: 5, Scope: BonusScope{Type: BonusScopeGroup, ID: 9}, Amount: 1, Remaining: 1},
	}
	require.Equal(t, BonusStatusActive, list[0].Status(now))
	require.Equal(t, BonusStatusExpired, list[1].Status(now))
	require.Equal(t, BonusStatusExhausted, list[2].Status(now))
	require.Equal(t, BonusStatusRevoked, list[3].Status(now))
	require.InDelta(t, 2.0, ApplicableBonusTotal(list, BonusRequestScope{ChannelID: 1}, now), 1e-12)
	require.InDelta(t, 3.0, ApplicableBonusTotal(list, BonusRequestScope{ChannelID: 1, GroupID: 9}, now), 1e-12)
	require.Zero(t, ApplicableBonusTotal(list, BonusRequestScope{}, now))

	overview := buildBonusBalanceOverview(list, now)
	require.InDelta(t, 3.0, overview.TotalRemaining, 1e-12)
	require.Len(t, overview.Scopes, 2)
	require.Equal(t, scope, overview.Scopes[0].Scope)
}

// ---------------------------------------------------------------------------
// 准入：通用余额不足时计入本次请求范围内的赠送余额
// ---------------------------------------------------------------------------

type bonusEligibilityStub struct {
	bonus float64
	err   error
	calls int
	mu    sync.Mutex
}

func (s *bonusEligibilityStub) ApplicableBonusBalance(context.Context, int64, *Group, string) (float64, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.bonus, s.err
}

func (s *bonusEligibilityStub) ResolveBonusRequestScope(_ context.Context, group *Group, channelID int64, platform string) BonusRequestScope {
	scope := BonusRequestScope{ChannelID: channelID, Platform: platform}
	if group != nil {
		scope.GroupID = group.ID
	}
	return scope
}

func (s *bonusEligibilityStub) InvalidateUserBonus(int64) {}

func TestCheckBillingEligibility_BonusCoversExhaustedGeneralBalance(t *testing.T) {
	group := &Group{ID: 3, Platform: PlatformAnthropic}
	cases := []struct {
		name    string
		balance float64
		bonus   float64
		reserve float64
		wantErr error
		calls   int
	}{
		{name: "general sufficient skips bonus lookup", balance: 5, bonus: 0, calls: 0},
		{name: "zero general with bonus", balance: 0, bonus: 1, calls: 1},
		{name: "overdrawn general with bonus", balance: -3, bonus: 0.5, calls: 1},
		{name: "zero general without bonus", balance: 0, bonus: 0, wantErr: ErrInsufficientBalance, calls: 1},
		{name: "sum reaches reserve", balance: 0.004, bonus: 0.006, reserve: 0.01, calls: 1},
		{name: "sum below reserve", balance: 0.002, bonus: 0.006, reserve: 0.01, wantErr: ErrInsufficientBalance, calls: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Billing.MinimumBalanceReserve = tc.reserve
			svc := NewBillingCacheService(&balanceEligibilityCacheStub{balance: tc.balance}, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(svc.Stop)
			stub := &bonusEligibilityStub{bonus: tc.bonus}
			svc.SetBonusBalanceEligibility(stub)
			err := svc.CheckBillingEligibility(context.Background(), &User{ID: 1}, nil, group, nil, "")
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.calls, stub.calls)
		})
	}
}

func TestCheckBillingEligibility_BonusLookupFailureIsServiceUnavailable(t *testing.T) {
	svc := NewBillingCacheService(&balanceEligibilityCacheStub{balance: 0}, nil, nil, nil, nil, nil, &config.Config{}, nil)
	t.Cleanup(svc.Stop)
	svc.SetBonusBalanceEligibility(&bonusEligibilityStub{err: errors.New("db down")})
	err := svc.CheckBillingEligibility(context.Background(), &User{ID: 1}, nil, &Group{ID: 1}, nil, "")
	require.ErrorIs(t, err, ErrBillingServiceUnavailable)
}

func TestGeneralBalanceCostExcludesBonus(t *testing.T) {
	p := &postUsageBillingParams{Cost: &CostBreakdown{ActualCost: 1.5}}
	require.InDelta(t, 1.5, generalBalanceCost(p, nil), 1e-12)
	require.InDelta(t, 1.0, generalBalanceCost(p, &UsageBillingApplyResult{BonusCost: 0.5}), 1e-12)
	require.Zero(t, generalBalanceCost(p, &UsageBillingApplyResult{BonusCost: 1.5}))

	newBalance := 2.0
	oldBalance, _ := resolveBalanceTransition(p, &UsageBillingApplyResult{NewBalance: &newBalance, BonusCost: 0.5})
	require.InDelta(t, 3.0, oldBalance, 1e-12)
}

func TestSyncBalanceCacheAfterDeduction_SkipsWhenFullyPaidByBonus(t *testing.T) {
	cache := &balanceEligibilityCacheStub{balance: 10}
	svc := NewBillingCacheService(cache, nil, nil, nil, nil, nil, &config.Config{}, nil)
	t.Cleanup(svc.Stop)
	syncBalanceCacheAfterDeduction(context.Background(), &postUsageBillingParams{
		Cost: &CostBreakdown{ActualCost: 0.75},
		User: &User{ID: 1},
	}, &billingDeps{billingCacheService: svc}, &UsageBillingApplyResult{Applied: true, BonusCost: 0.75})
	require.Zero(t, cache.deductCalls.Load())
	require.Zero(t, cache.invalidateCalls.Load())
}

// ---------------------------------------------------------------------------
// BonusBalanceService：快照缓存、失效与用量回填
// ---------------------------------------------------------------------------

type bonusRepoStub struct {
	BonusBalanceRepository
	mu          sync.Mutex
	active      []BonusBalance
	activeCalls int
	consumed    map[BonusRequestKey]float64
	granted     []BonusGrantInput
	expired     []int64
}

func (r *bonusRepoStub) ListActiveByUser(context.Context, int64) ([]BonusBalance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.activeCalls++
	return append([]BonusBalance(nil), r.active...), nil
}

func (r *bonusRepoStub) SumConsumedByRequests(_ context.Context, keys []BonusRequestKey) (map[BonusRequestKey]float64, error) {
	out := map[BonusRequestKey]float64{}
	for _, k := range keys {
		if v, ok := r.consumed[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (r *bonusRepoStub) Grant(_ context.Context, in *BonusGrantInput) (*BonusBalance, error) {
	r.granted = append(r.granted, *in)
	return &BonusBalance{ID: 1, UserID: in.UserID, Scope: in.Scope, Amount: in.Amount, Remaining: in.Amount}, nil
}

func (r *bonusRepoStub) ExpireDue(context.Context, int) ([]int64, error) { return r.expired, nil }

func (r *bonusRepoStub) ListLogs(context.Context, int64, BonusBalanceLogFilter, pagination.PaginationParams) ([]BonusBalanceLog, *pagination.PaginationResult, error) {
	return nil, &pagination.PaginationResult{}, nil
}

func TestBonusBalanceService_SnapshotCachedAndInvalidated(t *testing.T) {
	repo := &bonusRepoStub{active: []BonusBalance{{ID: 1, Scope: BonusScope{Type: BonusScopeGroup, ID: 4}, Amount: 3, Remaining: 3}}}
	svc := NewBonusBalanceService(repo, nil, nil)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	group := &Group{ID: 4, Platform: PlatformOpenAI}

	got, err := svc.ApplicableBonusBalance(context.Background(), 1, group, "")
	require.NoError(t, err)
	require.InDelta(t, 3.0, got, 1e-12)
	_, _ = svc.ApplicableBonusBalance(context.Background(), 1, group, "")
	require.Equal(t, 1, repo.activeCalls, "second lookup within TTL must hit the snapshot")

	repo.active = nil
	svc.InvalidateUserBonus(1)
	got, err = svc.ApplicableBonusBalance(context.Background(), 1, group, "")
	require.NoError(t, err)
	require.Zero(t, got)
	require.Equal(t, 2, repo.activeCalls)

	now = now.Add(bonusSnapshotTTL + time.Second)
	_, _ = svc.ApplicableBonusBalance(context.Background(), 1, group, "")
	require.Equal(t, 3, repo.activeCalls, "expired snapshot must reload")

	// 分组不匹配时不读库也返回 0
	got, err = svc.ApplicableBonusBalance(context.Background(), 1, nil, "")
	require.NoError(t, err)
	require.Zero(t, got)
}

func TestBonusBalanceService_GrantValidation(t *testing.T) {
	repo := &bonusRepoStub{}
	svc := NewBonusBalanceService(repo, nil, nil)
	ctx := context.Background()
	_, err := svc.Grant(ctx, BonusGrantInput{UserID: 1, Scope: BonusScope{Type: BonusScopePlatform, Platform: "openai"}, Amount: 0})
	require.ErrorIs(t, err, ErrBonusBalanceInvalidAmount)
	past := time.Now().Add(-time.Hour)
	_, err = svc.Grant(ctx, BonusGrantInput{UserID: 1, Scope: BonusScope{Type: BonusScopePlatform, Platform: "openai"}, Amount: 1, ExpiresAt: &past})
	require.ErrorIs(t, err, ErrBonusBalanceInvalidExpiry)
	_, err = svc.Grant(ctx, BonusGrantInput{UserID: 1, Scope: BonusScope{Type: BonusScopeChannel, ID: 3}, Amount: 1})
	require.ErrorIs(t, err, ErrBonusScopeTargetNotFound, "channel scope needs an existing channel")
	b, err := svc.Grant(ctx, BonusGrantInput{UserID: 1, Scope: BonusScope{Type: " platform ", Platform: "OpenAI"}, Amount: 2})
	require.NoError(t, err)
	require.Equal(t, "openai", b.Scope.Platform)
	require.Equal(t, "openai", b.ScopeName)
	require.Len(t, repo.granted, 1)
}

func TestBonusBalanceService_AnnotateUsageLogs(t *testing.T) {
	repo := &bonusRepoStub{consumed: map[BonusRequestKey]float64{{RequestID: "r1", APIKeyID: 7}: 0.25}}
	svc := NewBonusBalanceService(repo, nil, nil)
	logs := []UsageLog{
		{RequestID: "r1", APIKeyID: 7, ActualCost: 1, BillingType: BillingTypeBalance},
		{RequestID: "r2", APIKeyID: 7, ActualCost: 1, BillingType: BillingTypeBalance},
		{RequestID: "r1", APIKeyID: 8, ActualCost: 1, BillingType: BillingTypeSubscription},
	}
	svc.AnnotateUsageLogs(context.Background(), logs)
	require.NotNil(t, logs[0].BonusCost)
	require.InDelta(t, 0.25, *logs[0].BonusCost, 1e-12)
	require.Nil(t, logs[1].BonusCost)
	require.Nil(t, logs[2].BonusCost)

	var nilSvc *BonusBalanceService
	nilSvc.AnnotateUsageLogs(context.Background(), logs) // 未注入时安全
}

func TestBonusBalanceService_ExpireDueInvalidatesSnapshots(t *testing.T) {
	repo := &bonusRepoStub{active: []BonusBalance{{ID: 1, Scope: BonusScope{Type: BonusScopeGroup, ID: 4}, Amount: 1, Remaining: 1}}, expired: []int64{1}}
	svc := NewBonusBalanceService(repo, nil, nil)
	_, _ = svc.ApplicableBonusBalance(context.Background(), 1, &Group{ID: 4}, "")
	n, err := svc.ExpireDue(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	_, _ = svc.ApplicableBonusBalance(context.Background(), 1, &Group{ID: 4}, "")
	require.Equal(t, 2, repo.activeCalls)
}

func TestBuildUsageBillingCommandKeepsFingerprintIndependentOfBonusScope(t *testing.T) {
	a := &UsageBillingCommand{RequestID: "r", APIKeyID: 1, UserID: 2, AccountID: 3, BalanceCost: 1}
	b := &UsageBillingCommand{RequestID: "r", APIKeyID: 1, UserID: 2, AccountID: 3, BalanceCost: 1, BonusScope: BonusRequestScope{ChannelID: 9}}
	a.Normalize()
	b.Normalize()
	require.Equal(t, a.RequestFingerprint, b.RequestFingerprint)
}
