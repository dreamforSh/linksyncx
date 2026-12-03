package repository

import (
	"context"
	"database/sql"
	"sort"

	"github.com/lib/pq"
	"github.com/shopspring/decimal"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// usageBillingBonusCandidatesSQL 锁定用户当前可用的全部赠送余额。
//
// 只锁未到期且有剩余的记录（到期清理用 SKIP LOCKED 处理已到期的记录，两者不相交）。
// 加锁顺序按扣费优先级（到期时间、ID），同一用户的并发计费事务以相同顺序加锁，不会互相死锁；
// 管理端发放只插入新行、扣回只锁单行，也不会与之形成环。
// 计费事务的整体加锁顺序为 user_subscriptions → user_bonus_balances → users → api_keys → accounts。
const usageBillingBonusCandidatesSQL = `
	SELECT id, scope_type, COALESCE(scope_id, 0), COALESCE(platform, ''), remaining, expires_at
	FROM user_bonus_balances
	WHERE user_id = $1 AND remaining > 0 AND (expires_at IS NULL OR expires_at > NOW())
	ORDER BY expires_at ASC NULLS LAST, id ASC
	FOR UPDATE
`

// usageBillingBonusUpdateSQL 按分配结果扣减剩余额。remaining >= take 由行锁保证，
// CHECK (remaining >= 0) 兜底：任何越界都会让整个计费事务失败而不是写出负的赠送余额。
const usageBillingBonusUpdateSQL = `
	UPDATE user_bonus_balances b
	SET remaining = b.remaining - t.take, updated_at = NOW()
	FROM unnest($1::bigint[], $2::numeric[]) AS t(id, take)
	WHERE b.id = t.id AND b.remaining >= t.take
`

const usageBillingBonusLogSQL = `
	INSERT INTO user_bonus_balance_logs (user_id, bonus_balance_id, type, amount, remaining_after, request_id, api_key_id)
	SELECT $1, t.balance_id, 'consume', -t.take, t.remaining_after, t.request_id, t.api_key_id
	FROM unnest($2::bigint[], $3::numeric[], $4::numeric[], $5::text[], $6::bigint[])
		WITH ORDINALITY AS t(balance_id, take, remaining_after, request_id, api_key_id, ord)
	ORDER BY t.ord
`

// consumeUsageBillingBonus 在计费事务内按命令顺序从赠送余额扣费，返回每条命令由赠送余额支付的金额。
// 未认领（applied=false）、没有余额扣费或没有消费范围的命令不参与分配。
func consumeUsageBillingBonus(ctx context.Context, tx *sql.Tx, userID int64, cmds []*service.UsageBillingCommand, applied []bool) ([]decimal.Decimal, error) {
	paid := make([]decimal.Decimal, len(cmds))
	reqs := make([]service.BonusAllocationRequest, len(cmds))
	need := false
	for i, cmd := range cmds {
		if !applied[i] || cmd == nil || !(cmd.BalanceCost > 0) || cmd.BonusScope.IsZero() {
			continue
		}
		reqs[i] = service.BonusAllocationRequest{Cost: usageBillingAmount(cmd.BalanceCost), Scope: cmd.BonusScope}
		need = true
	}
	if !need {
		return paid, nil
	}

	cands, err := lockUsageBillingBonusCandidates(ctx, tx, userID)
	if err != nil || len(cands) == 0 {
		return paid, err
	}

	paid, allocs := service.AllocateBonusBalances(cands, reqs)
	if len(allocs) == 0 {
		return paid, nil
	}

	// 同一笔赠送余额被多条命令扣到时合并成一次更新。
	takeByID := make(map[int64]decimal.Decimal, len(allocs))
	for _, a := range allocs {
		takeByID[a.BalanceID] = takeByID[a.BalanceID].Add(a.Amount)
	}
	ids := make([]int64, 0, len(takeByID))
	for id := range takeByID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	takes := make([]string, len(ids))
	for i, id := range ids {
		takes[i] = takeByID[id].String()
	}
	res, err := tx.ExecContext(ctx, usageBillingBonusUpdateSQL, pq.Array(ids), pq.Array(takes))
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n != int64(len(ids)) {
		// 行已加锁，不可能被并发改小；出现即说明数据异常，回滚整个计费事务。
		return nil, errUsageBillingBonusConflict
	}

	balanceIDs := make([]int64, len(allocs))
	amounts := make([]string, len(allocs))
	remainings := make([]string, len(allocs))
	requestIDs := make([]string, len(allocs))
	apiKeyIDs := make([]int64, len(allocs))
	for i, a := range allocs {
		balanceIDs[i] = a.BalanceID
		amounts[i] = a.Amount.String()
		remainings[i] = a.RemainingAfter.String()
		requestIDs[i] = cmds[a.Request].RequestID
		apiKeyIDs[i] = cmds[a.Request].APIKeyID
	}
	if _, err := tx.ExecContext(ctx, usageBillingBonusLogSQL, userID,
		pq.Array(balanceIDs), pq.Array(amounts), pq.Array(remainings), pq.Array(requestIDs), pq.Array(apiKeyIDs)); err != nil {
		return nil, err
	}
	return paid, nil
}

func lockUsageBillingBonusCandidates(ctx context.Context, tx *sql.Tx, userID int64) (_ []service.BonusAllocationCandidate, err error) {
	rows, err := tx.QueryContext(ctx, usageBillingBonusCandidatesSQL, userID)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	var cands []service.BonusAllocationCandidate
	for rows.Next() {
		var (
			c       service.BonusAllocationCandidate
			expires sql.NullTime
		)
		if err := rows.Scan(&c.ID, &c.Scope.Type, &c.Scope.ID, &c.Scope.Platform, &c.Remaining, &expires); err != nil {
			return nil, err
		}
		c.ExpiresAt = bonusNullTime(expires)
		cands = append(cands, c)
	}
	return cands, rows.Err()
}
