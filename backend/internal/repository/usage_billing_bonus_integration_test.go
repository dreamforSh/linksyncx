//go:build integration

package repository

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// 同一用户的大量并发计费：赠送余额恰好被扣完、不会为负，超出部分全部落到通用余额，
// 每笔请求的赠送余额消费流水与结果一致。单条 Apply 与按用户合并的 ApplyBatch 都会被走到。
func TestUsageBillingBonus_ConcurrentRequestsNeverOverspendBonus(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := NewUsageBillingRepository(client, integrationDB)
	lanes := service.NewUsageBillingLaneCombiner(repo)
	defer lanes.Stop()
	bonusRepo := NewBonusBalanceRepository(client)

	suffix := uuid.NewString()
	user := mustCreateUser(t, client, &service.User{Email: "bonus-concurrency-" + suffix + "@example.com", PasswordHash: "hash", Balance: 100})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-bonus-concurrency-" + suffix, Name: "bonus"})
	account := mustCreateAccount(t, client, &service.Account{Name: "bonus-concurrency-" + suffix, Type: service.AccountTypeAPIKey})

	soon := time.Now().Add(time.Hour)
	_, err := bonusRepo.Grant(ctx, &service.BonusGrantInput{UserID: user.ID, Scope: service.BonusScope{Type: service.BonusScopeChannel, ID: 77}, Amount: 1.5, Source: service.BonusSourceAdmin})
	require.NoError(t, err)
	_, err = bonusRepo.Grant(ctx, &service.BonusGrantInput{UserID: user.ID, Scope: service.BonusScope{Type: service.BonusScopeChannel, ID: 77}, Amount: 0.5, ExpiresAt: &soon, Source: service.BonusSourceAdmin})
	require.NoError(t, err)
	// 其他渠道的赠送余额不得被动用
	other, err := bonusRepo.Grant(ctx, &service.BonusGrantInput{UserID: user.ID, Scope: service.BonusScope{Type: service.BonusScopeChannel, ID: 78}, Amount: 5, Source: service.BonusSourceAdmin})
	require.NoError(t, err)

	const n = 200
	const cost = 0.03 // 共 6.00：赠送 2.00，通用 4.00
	results := make([]*service.UsageBillingApplyResult, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			results[i], errs[i] = lanes.Apply(callCtx, &service.UsageBillingCommand{
				RequestID:   fmt.Sprintf("bonus-%s-%d", suffix, i),
				APIKeyID:    key.ID,
				UserID:      user.ID,
				AccountID:   account.ID,
				AccountType: service.AccountTypeAPIKey,
				BalanceCost: cost,
				BonusScope:  service.BonusRequestScope{ChannelID: 77, GroupID: 1, Platform: service.PlatformAnthropic},
			})
		}(i)
	}
	close(start)
	wg.Wait()

	var bonusPaid float64
	for i := 0; i < n; i++ {
		require.NoError(t, errs[i], "request %d", i)
		require.True(t, results[i].Applied)
		require.GreaterOrEqual(t, results[i].BonusCost, 0.0)
		require.LessOrEqual(t, results[i].BonusCost, cost+1e-9)
		bonusPaid += results[i].BonusCost
	}
	require.InDelta(t, 2.0, bonusPaid, 1e-6)

	var balance, remaining, minRemaining float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance FROM users WHERE id = $1", user.ID).Scan(&balance))
	require.InDelta(t, 96.0, balance, 1e-6)
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(remaining), 0), COALESCE(MIN(remaining), 0) FROM user_bonus_balances WHERE user_id = $1 AND scope_id = 77", user.ID).
		Scan(&remaining, &minRemaining))
	require.Zero(t, remaining)
	require.GreaterOrEqual(t, minRemaining, 0.0)

	untouched, err := bonusRepo.GetByID(ctx, other.ID)
	require.NoError(t, err)
	require.InDelta(t, 5.0, untouched.Remaining, 1e-9)

	var consumed float64
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		"SELECT -COALESCE(SUM(amount), 0) FROM user_bonus_balance_logs WHERE user_id = $1 AND type = 'consume'", user.ID).Scan(&consumed))
	require.InDelta(t, 2.0, consumed, 1e-6)

	// 重放同一批请求不得重复扣赠送余额
	res, err := repo.Apply(ctx, &service.UsageBillingCommand{
		RequestID: fmt.Sprintf("bonus-%s-%d", suffix, 0), APIKeyID: key.ID, UserID: user.ID, AccountID: account.ID,
		AccountType: service.AccountTypeAPIKey, BalanceCost: cost,
		BonusScope: service.BonusRequestScope{ChannelID: 77},
	})
	require.NoError(t, err)
	require.False(t, res.Applied)
}

// 到期清理与扣回：到期的赠送余额不再参与扣费，扣回不能超过剩余额。
func TestBonusBalanceRepository_ExpireAndRevoke(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	bonusRepo := NewBonusBalanceRepository(client)
	suffix := uuid.NewString()
	user := mustCreateUser(t, client, &service.User{Email: "bonus-expire-" + suffix + "@example.com", PasswordHash: "hash"})

	past := time.Now().Add(-time.Minute)
	expired, err := bonusRepo.Grant(ctx, &service.BonusGrantInput{UserID: user.ID, Scope: service.BonusScope{Type: service.BonusScopePlatform, Platform: "openai"}, Amount: 1, ExpiresAt: &past, Source: service.BonusSourceAdmin})
	require.NoError(t, err)
	live, err := bonusRepo.Grant(ctx, &service.BonusGrantInput{UserID: user.ID, Scope: service.BonusScope{Type: service.BonusScopePlatform, Platform: "openai"}, Amount: 2, Source: service.BonusSourceAdmin})
	require.NoError(t, err)

	active, err := bonusRepo.ListActiveByUser(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, active, 1)
	require.Equal(t, live.ID, active[0].ID)

	users, err := bonusRepo.ExpireDue(ctx, 1000)
	require.NoError(t, err)
	require.Contains(t, users, user.ID)
	got, err := bonusRepo.GetByID(ctx, expired.ID)
	require.NoError(t, err)
	require.Zero(t, got.Remaining)
	require.NotNil(t, got.ExpiredAt)

	b, revoked, err := bonusRepo.Revoke(ctx, user.ID, live.ID, 0.5, nil, "partial")
	require.NoError(t, err)
	require.InDelta(t, 0.5, revoked, 1e-9)
	require.InDelta(t, 1.5, b.Remaining, 1e-9)
	b, revoked, err = bonusRepo.Revoke(ctx, user.ID, live.ID, 100, nil, "rest")
	require.NoError(t, err)
	require.InDelta(t, 1.5, revoked, 1e-9)
	require.Zero(t, b.Remaining)
	_, _, err = bonusRepo.Revoke(ctx, user.ID, live.ID, 0, nil, "")
	require.ErrorIs(t, err, service.ErrBonusBalanceNotRevocable)
	_, _, err = bonusRepo.Revoke(ctx, user.ID+1, live.ID, 0, nil, "")
	require.ErrorIs(t, err, service.ErrBonusBalanceNotFound)
}
