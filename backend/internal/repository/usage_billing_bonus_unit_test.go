//go:build unit

package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const (
	bonusCandidatesSQLPattern = `(?s)SELECT id, scope_type, COALESCE\(scope_id, 0\), COALESCE\(platform, ''\), remaining, expires_at\s+FROM user_bonus_balances.*FOR UPDATE`
	bonusUpdateSQLPattern     = `(?s)UPDATE user_bonus_balances b\s+SET remaining = b.remaining - t.take`
	bonusLogSQLPattern        = `(?s)INSERT INTO user_bonus_balance_logs .*'consume'`
)

func bonusCandidateRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "scope_type", "scope_id", "platform", "remaining", "expires_at"})
}

// 赠送余额只够一部分：先扣赠送余额（先到期的先扣），剩余部分扣通用余额。
func TestApplyUsageBillingEffects_ConsumesBonusBeforeGeneralBalance(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	soon := time.Now().Add(time.Hour)
	mock.ExpectBegin()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	mock.ExpectQuery(bonusCandidatesSQLPattern).
		WithArgs(int64(42)).
		WillReturnRows(bonusCandidateRows().
			AddRow(int64(11), "channel", int64(7), "", "3", nil).
			AddRow(int64(12), "channel", int64(7), "", "1", soon).
			AddRow(int64(13), "group", int64(99), "", "50", nil)) // 不同范围
	mock.ExpectExec(bonusUpdateSQLPattern).
		WithArgs(`{11,12}`, `{"3","1"}`).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(bonusLogSQLPattern).
		WithArgs(int64(42), `{12,11}`, `{"1","3"}`, `{"0","0"}`, `{"req-1","req-1"}`, `{5,5}`).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectQuery(conditionalBalanceDeductSQL).
		WithArgs(6.0, int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(94.0))
	mock.ExpectCommit()

	result := &service.UsageBillingApplyResult{Applied: true}
	err = (&usageBillingRepository{}).applyUsageBillingEffects(ctx, tx, &service.UsageBillingCommand{
		RequestID:   "req-1",
		APIKeyID:    5,
		UserID:      42,
		BalanceCost: 10,
		BonusScope:  service.BonusRequestScope{ChannelID: 7, GroupID: 3, Platform: "anthropic"},
	}, result)
	require.NoError(t, err)
	require.InDelta(t, 4.0, result.BonusCost, 1e-12)
	require.NotNil(t, result.NewBalance)
	require.InDelta(t, 94.0, *result.NewBalance, 1e-12)
	require.False(t, result.BalanceOverdrafted)
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

// 赠送余额足够：通用余额不动，NewBalance 为空（没有通用余额扣减）。
func TestApplyUsageBillingEffects_FullyPaidByBonusSkipsGeneralBalance(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	mock.ExpectQuery(bonusCandidatesSQLPattern).
		WithArgs(int64(42)).
		WillReturnRows(bonusCandidateRows().AddRow(int64(11), "platform", int64(0), "openai", "2.5", nil))
	mock.ExpectExec(bonusUpdateSQLPattern).
		WithArgs(`{11}`, `{"0.75"}`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(bonusLogSQLPattern).
		WithArgs(int64(42), `{11}`, `{"0.75"}`, `{"1.75"}`, `{"r"}`, `{1}`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	result := &service.UsageBillingApplyResult{Applied: true}
	err = (&usageBillingRepository{}).applyUsageBillingEffects(ctx, tx, &service.UsageBillingCommand{
		RequestID: "r", APIKeyID: 1, UserID: 42, BalanceCost: 0.75,
		BonusScope: service.BonusRequestScope{Platform: "openai"},
	}, result)
	require.NoError(t, err)
	require.InDelta(t, 0.75, result.BonusCost, 1e-12)
	require.Nil(t, result.NewBalance)
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

// 没有可用赠送余额（全部到期 / 用完）时只多一条加锁查询，余额扣减与透支语义不变。
func TestApplyUsageBillingEffects_NoBonusFallsBackToGeneralWithOverdraft(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	mock.ExpectQuery(bonusCandidatesSQLPattern).WithArgs(int64(42)).WillReturnRows(bonusCandidateRows())
	mock.ExpectQuery(conditionalBalanceDeductSQL).WithArgs(2.0, int64(42)).WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(overdraftBalanceDeductSQL).WithArgs(2.0, int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(-1.0))
	mock.ExpectCommit()

	result := &service.UsageBillingApplyResult{Applied: true}
	err = (&usageBillingRepository{}).applyUsageBillingEffects(ctx, tx, &service.UsageBillingCommand{
		RequestID: "r", APIKeyID: 1, UserID: 42, BalanceCost: 2,
		BonusScope: service.BonusRequestScope{GroupID: 3},
	}, result)
	require.NoError(t, err)
	require.Zero(t, result.BonusCost)
	require.True(t, result.BalanceOverdrafted)
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

// 行锁下剩余额不应被并发改小；若更新行数不符，整个计费事务必须失败而不是写出负的赠送余额。
func TestConsumeUsageBillingBonus_FailsWhenRowLockInvariantBroken(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	mock.ExpectQuery(bonusCandidatesSQLPattern).WithArgs(int64(1)).
		WillReturnRows(bonusCandidateRows().AddRow(int64(11), "group", int64(3), "", "1", nil))
	mock.ExpectExec(bonusUpdateSQLPattern).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()

	_, err = consumeUsageBillingBonus(ctx, tx, 1, []*service.UsageBillingCommand{{
		RequestID: "r", APIKeyID: 1, UserID: 1, BalanceCost: 0.5, BonusScope: service.BonusRequestScope{GroupID: 3},
	}}, []bool{true})
	require.ErrorIs(t, err, errUsageBillingBonusConflict)
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}

// 命令没有范围或不需要扣余额时不查询赠送余额。
func TestConsumeUsageBillingBonus_SkipsWithoutScope(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectBegin()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)

	paid, err := consumeUsageBillingBonus(ctx, tx, 1, []*service.UsageBillingCommand{
		{RequestID: "a", BalanceCost: 1},
		{RequestID: "b", BalanceCost: 0, BonusScope: service.BonusRequestScope{GroupID: 1}},
		{RequestID: "c", BalanceCost: 1, BonusScope: service.BonusRequestScope{GroupID: 1}},
	}, []bool{true, true, false})
	require.NoError(t, err)
	for _, p := range paid {
		require.True(t, p.IsZero())
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

// 批量计费：多条命令按顺序共享赠送余额，通用余额只扣不足部分，逐条结果按顺序推算。
func TestApplyUsageBillingBatchBalance_UsesBonusPerCommand(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	scope := service.BonusRequestScope{ChannelID: 7}
	cmds := []*service.UsageBillingCommand{
		{RequestID: "a", APIKeyID: 1, UserID: 42, BalanceCost: 0.6, BonusScope: scope},
		{RequestID: "b", APIKeyID: 1, UserID: 42, BalanceCost: 0.6, BonusScope: scope},
		{RequestID: "c", APIKeyID: 1, UserID: 42, BalanceCost: 0.5, BonusScope: service.BonusRequestScope{ChannelID: 8}},
	}
	applied := []bool{true, true, true}
	mock.ExpectQuery(bonusCandidatesSQLPattern).WithArgs(int64(42)).
		WillReturnRows(bonusCandidateRows().AddRow(int64(11), "channel", int64(7), "", "1", nil))
	mock.ExpectExec(bonusUpdateSQLPattern).WithArgs(`{11}`, `{"1"}`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(bonusLogSQLPattern).
		WithArgs(int64(42), `{11,11}`, `{"0.6","0.4"}`, `{"0.4","0"}`, `{"a","b"}`, `{1,1}`).
		WillReturnResult(sqlmock.NewResult(0, 2))
	// 通用余额：b 的 0.2 + c 的 0.5 = 0.7
	mock.ExpectQuery(`(?s)UPDATE users\s+SET balance = balance - \$1`).
		WithArgs("0.7", int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow("0.1"))
	mock.ExpectCommit()

	outcomes := make([]service.UsageBillingBatchOutcome, len(cmds))
	for i := range outcomes {
		outcomes[i].Result = &service.UsageBillingApplyResult{Applied: true}
	}
	paid, err := consumeUsageBillingBonus(ctx, tx, 42, cmds, applied)
	require.NoError(t, err)
	require.NoError(t, applyUsageBillingBatchBalance(ctx, tx, 42, cmds, applied, paid, outcomes))
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())

	require.InDelta(t, 0.6, outcomes[0].Result.BonusCost, 1e-12)
	require.Nil(t, outcomes[0].Result.NewBalance, "fully paid by bonus")
	require.InDelta(t, 0.4, outcomes[1].Result.BonusCost, 1e-12)
	require.InDelta(t, 0.6, *outcomes[1].Result.NewBalance, 1e-12) // 0.8 - 0.2
	require.False(t, outcomes[1].Result.BalanceOverdrafted)
	require.Zero(t, outcomes[2].Result.BonusCost)
	require.InDelta(t, 0.1, *outcomes[2].Result.NewBalance, 1e-12)
}
