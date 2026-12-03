package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/shopspring/decimal"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type bonusBalanceRepository struct {
	client *dbent.Client
}

// NewBonusBalanceRepository 赠送余额仓储。所有写入走原生 SQL，并从 ctx 复用调用方的事务。
func NewBonusBalanceRepository(client *dbent.Client) service.BonusBalanceRepository {
	return &bonusBalanceRepository{client: client}
}

const bonusBalanceColumns = `id, user_id, scope_type, COALESCE(scope_id, 0), COALESCE(platform, ''), amount, remaining,
	expires_at, source, COALESCE(source_ref, ''), COALESCE(notes, ''), created_by, revoked_at, expired_at, created_at, updated_at`

type bonusRowScanner interface {
	Scan(dest ...any) error
}

func scanBonusBalance(row bonusRowScanner) (*service.BonusBalance, error) {
	var (
		b                    service.BonusBalance
		expiresAt, revokedAt sql.NullTime
		expiredAt            sql.NullTime
		createdBy            sql.NullInt64
	)
	if err := row.Scan(&b.ID, &b.UserID, &b.Scope.Type, &b.Scope.ID, &b.Scope.Platform, &b.Amount, &b.Remaining,
		&expiresAt, &b.Source, &b.SourceRef, &b.Notes, &createdBy, &revokedAt, &expiredAt, &b.CreatedAt, &b.UpdatedAt); err != nil {
		return nil, err
	}
	b.ExpiresAt = bonusNullTime(expiresAt)
	b.RevokedAt = bonusNullTime(revokedAt)
	b.ExpiredAt = bonusNullTime(expiredAt)
	if createdBy.Valid {
		v := createdBy.Int64
		b.CreatedBy = &v
	}
	return &b, nil
}

func bonusNullTime(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}

func nullableInt64(v *int64) any {
	if v == nil || *v <= 0 {
		return nil
	}
	return *v
}

func nullableString(v string) any {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	return v
}

func (r *bonusBalanceRepository) Grant(ctx context.Context, in *service.BonusGrantInput) (*service.BonusBalance, error) {
	if in == nil {
		return nil, service.ErrBonusBalanceInvalidAmount
	}
	scope := in.Scope.Normalize()
	var scopeID, platform any
	if scope.Type == service.BonusScopePlatform {
		platform = scope.Platform
	} else {
		scopeID = scope.ID
	}
	amount := decimal.NewFromFloat(in.Amount).Round(service.UsageBillingMonetaryScale)
	if !amount.IsPositive() {
		return nil, service.ErrBonusBalanceInvalidAmount
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = service.BonusSourceAdmin
	}

	// 发放与发放流水在同一条语句内写入；用户不存在（或已删除）时不插入任何行。
	query := `
		WITH g AS (
			INSERT INTO user_bonus_balances
				(user_id, scope_type, scope_id, platform, amount, remaining, expires_at, source, source_ref, notes, created_by)
			SELECT u.id, $2, $3, $4, $5::numeric, $5::numeric, $6::timestamptz, $7, $8, $9, $10
			FROM users u
			WHERE u.id = $1 AND u.deleted_at IS NULL
			RETURNING *
		), l AS (
			INSERT INTO user_bonus_balance_logs (user_id, bonus_balance_id, type, amount, remaining_after, operator_id, notes)
			SELECT g.user_id, g.id, 'grant', g.amount, g.remaining, g.created_by, g.notes FROM g
		)
		SELECT ` + bonusBalanceColumns + ` FROM g`
	var expires any
	if in.ExpiresAt != nil {
		expires = in.ExpiresAt.UTC()
	}
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, query,
		in.UserID, scope.Type, scopeID, platform, amount.String(), expires, source,
		nullableString(in.SourceRef), nullableString(in.Notes), nullableInt64(in.OperatorID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrUserNotFound
	}
	b, err := scanBonusBalance(rows)
	if err != nil {
		return nil, err
	}
	return b, rows.Err()
}

// withBonusTx 在 ctx 已有事务时直接复用，否则开启新事务。
func (r *bonusBalanceRepository) withBonusTx(ctx context.Context, fn func(ctx context.Context, client *dbent.Client) error) error {
	if tx := dbent.TxFromContext(ctx); tx != nil {
		return fn(ctx, tx.Client())
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	txCtx := dbent.NewTxContext(ctx, tx)
	if err := fn(txCtx, tx.Client()); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (r *bonusBalanceRepository) Revoke(ctx context.Context, userID, id int64, amount float64, operatorID *int64, notes string) (*service.BonusBalance, float64, error) {
	var (
		out     *service.BonusBalance
		revoked decimal.Decimal
	)
	err := r.withBonusTx(ctx, func(ctx context.Context, client *dbent.Client) error {
		var remaining decimal.Decimal
		rows, err := client.QueryContext(ctx, `
			SELECT remaining FROM user_bonus_balances
			WHERE id = $1 AND user_id = $2
			FOR UPDATE
		`, id, userID)
		if err != nil {
			return err
		}
		found := rows.Next()
		if found {
			err = rows.Scan(&remaining)
		}
		if closeErr := rows.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		if !found {
			return service.ErrBonusBalanceNotFound
		}
		if !remaining.IsPositive() {
			return service.ErrBonusBalanceNotRevocable
		}
		revoked = remaining
		if amount > 0 {
			want := decimal.NewFromFloat(amount).Round(service.UsageBillingMonetaryScale)
			if want.IsPositive() && want.LessThan(remaining) {
				revoked = want
			}
		}
		after := remaining.Sub(revoked)

		urows, err := client.QueryContext(ctx, `
			UPDATE user_bonus_balances
			SET remaining = $2::numeric, revoked_at = NOW(), updated_at = NOW()
			WHERE id = $1
			RETURNING `+bonusBalanceColumns, id, after.String())
		if err != nil {
			return err
		}
		if urows.Next() {
			out, err = scanBonusBalance(urows)
		} else if err = urows.Err(); err == nil {
			err = service.ErrBonusBalanceNotFound
		}
		if closeErr := urows.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		_, err = client.ExecContext(ctx, `
			INSERT INTO user_bonus_balance_logs (user_id, bonus_balance_id, type, amount, remaining_after, operator_id, notes)
			VALUES ($1, $2, 'revoke', $3::numeric, $4::numeric, $5, $6)
		`, userID, id, revoked.Neg().String(), after.String(), nullableInt64(operatorID), nullableString(notes))
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return out, revoked.InexactFloat64(), nil
}

func (r *bonusBalanceRepository) GetByID(ctx context.Context, id int64) (*service.BonusBalance, error) {
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx,
		`SELECT `+bonusBalanceColumns+` FROM user_bonus_balances WHERE id = $1`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrBonusBalanceNotFound
	}
	return scanBonusBalance(rows)
}

func (r *bonusBalanceRepository) listBalances(ctx context.Context, query string, args ...any) (_ []service.BonusBalance, err error) {
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	out := make([]service.BonusBalance, 0)
	for rows.Next() {
		b, scanErr := scanBonusBalance(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (r *bonusBalanceRepository) ListByUser(ctx context.Context, userID int64) ([]service.BonusBalance, error) {
	return r.listBalances(ctx, `
		SELECT `+bonusBalanceColumns+`
		FROM user_bonus_balances
		WHERE user_id = $1
		ORDER BY (remaining > 0) DESC, expires_at ASC NULLS LAST, id DESC
		LIMIT 500
	`, userID)
}

func (r *bonusBalanceRepository) ListActiveByUser(ctx context.Context, userID int64) ([]service.BonusBalance, error) {
	return r.listBalances(ctx, `
		SELECT `+bonusBalanceColumns+`
		FROM user_bonus_balances
		WHERE user_id = $1 AND remaining > 0 AND (expires_at IS NULL OR expires_at > NOW())
		ORDER BY expires_at ASC NULLS LAST, id ASC
	`, userID)
}

func (r *bonusBalanceRepository) ListLogs(ctx context.Context, userID int64, filter service.BonusBalanceLogFilter, params pagination.PaginationParams) (_ []service.BonusBalanceLog, _ *pagination.PaginationResult, err error) {
	where := []string{"l.user_id = $1"}
	args := []any{userID}
	if filter.BonusBalanceID > 0 {
		args = append(args, filter.BonusBalanceID)
		where = append(where, fmt.Sprintf("l.bonus_balance_id = $%d", len(args)))
	}
	if t := strings.TrimSpace(filter.Type); t != "" {
		args = append(args, t)
		where = append(where, fmt.Sprintf("l.type = $%d", len(args)))
	}
	cond := strings.Join(where, " AND ")
	client := clientFromContext(ctx, r.client)

	var total int64
	countRows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM user_bonus_balance_logs l WHERE `+cond, args...)
	if err != nil {
		return nil, nil, err
	}
	if countRows.Next() {
		err = countRows.Scan(&total)
	}
	if closeErr := countRows.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, nil, err
	}

	args = append(args, params.Limit(), params.Offset())
	rows, err := client.QueryContext(ctx, `
		SELECT l.id, l.user_id, l.bonus_balance_id, l.type, l.amount, l.remaining_after,
			COALESCE(l.request_id, ''), l.api_key_id, l.operator_id, COALESCE(l.notes, ''), l.created_at,
			b.scope_type, COALESCE(b.scope_id, 0), COALESCE(b.platform, '')
		FROM user_bonus_balance_logs l
		JOIN user_bonus_balances b ON b.id = l.bonus_balance_id
		WHERE `+cond+fmt.Sprintf(`
		ORDER BY l.created_at DESC, l.id DESC
		LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	out := make([]service.BonusBalanceLog, 0)
	for rows.Next() {
		var (
			l                  service.BonusBalanceLog
			apiKeyID, operator sql.NullInt64
		)
		if err := rows.Scan(&l.ID, &l.UserID, &l.BonusBalanceID, &l.Type, &l.Amount, &l.RemainingAfter,
			&l.RequestID, &apiKeyID, &operator, &l.Notes, &l.CreatedAt,
			&l.Scope.Type, &l.Scope.ID, &l.Scope.Platform); err != nil {
			return nil, nil, err
		}
		if apiKeyID.Valid {
			v := apiKeyID.Int64
			l.APIKeyID = &v
		}
		if operator.Valid {
			v := operator.Int64
			l.OperatorID = &v
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return out, paginationResultFromTotal(total, params), nil
}

// bonusExpireDueSQL 清零已到期的赠送余额并写到期流水。SKIP LOCKED 避免与正在扣费的事务互等；
// 扣费事务本身只锁未到期的记录，两者处理的行不相交。
const bonusExpireDueSQL = `
	WITH due AS (
		SELECT id, user_id, remaining
		FROM user_bonus_balances
		WHERE remaining > 0 AND expires_at IS NOT NULL AND expires_at <= NOW()
		ORDER BY expires_at, id
		LIMIT $1
		FOR UPDATE SKIP LOCKED
	), upd AS (
		UPDATE user_bonus_balances b
		SET remaining = 0, expired_at = NOW(), updated_at = NOW()
		FROM due
		WHERE b.id = due.id
		RETURNING b.id
	), logs AS (
		INSERT INTO user_bonus_balance_logs (user_id, bonus_balance_id, type, amount, remaining_after)
		SELECT due.user_id, due.id, 'expire', -due.remaining, 0
		FROM due JOIN upd ON upd.id = due.id
	)
	SELECT DISTINCT user_id FROM due
`

func (r *bonusBalanceRepository) ExpireDue(ctx context.Context, limit int) (_ []int64, err error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, bonusExpireDueSQL, limit)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	var users []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		users = append(users, id)
	}
	return users, rows.Err()
}

func (r *bonusBalanceRepository) SumConsumedByRequests(ctx context.Context, keys []service.BonusRequestKey) (_ map[service.BonusRequestKey]float64, err error) {
	out := make(map[service.BonusRequestKey]float64)
	if len(keys) == 0 {
		return out, nil
	}
	requestIDs := make([]string, 0, len(keys))
	apiKeyIDs := make([]int64, 0, len(keys))
	for _, k := range keys {
		if strings.TrimSpace(k.RequestID) == "" {
			continue
		}
		requestIDs = append(requestIDs, k.RequestID)
		apiKeyIDs = append(apiKeyIDs, k.APIKeyID)
	}
	if len(requestIDs) == 0 {
		return out, nil
	}
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, `
		SELECT l.request_id, l.api_key_id, -SUM(l.amount)
		FROM user_bonus_balance_logs l
		JOIN unnest($1::text[], $2::bigint[]) AS k(request_id, api_key_id)
			ON l.request_id = k.request_id AND l.api_key_id = k.api_key_id
		WHERE l.type = 'consume'
		GROUP BY l.request_id, l.api_key_id
	`, pq.Array(requestIDs), pq.Array(apiKeyIDs))
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	for rows.Next() {
		var (
			k   service.BonusRequestKey
			sum float64
		)
		if err := rows.Scan(&k.RequestID, &k.APIKeyID, &sum); err != nil {
			return nil, err
		}
		out[k] = sum
	}
	return out, rows.Err()
}

func (r *bonusBalanceRepository) SumActiveByUsers(ctx context.Context, userIDs []int64) (_ map[int64]float64, err error) {
	out := make(map[int64]float64)
	if len(userIDs) == 0 {
		return out, nil
	}
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, `
		SELECT user_id, SUM(remaining)
		FROM user_bonus_balances
		WHERE user_id = ANY($1::bigint[]) AND remaining > 0 AND (expires_at IS NULL OR expires_at > NOW())
		GROUP BY user_id
	`, pq.Array(userIDs))
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	for rows.Next() {
		var (
			id  int64
			sum float64
		)
		if err := rows.Scan(&id, &sum); err != nil {
			return nil, err
		}
		out[id] = sum
	}
	return out, rows.Err()
}

// bonusScopeTypePtr 等把可选的赠送范围拆成兑换码 / 优惠码表上的三列。
func bonusScopeTypePtr(scope *service.BonusScope) *string {
	if scope == nil || scope.Type == "" {
		return nil
	}
	v := scope.Type
	return &v
}

func bonusScopeIDPtr(scope *service.BonusScope) *int64 {
	if scope == nil || scope.Type == service.BonusScopePlatform || scope.ID <= 0 {
		return nil
	}
	v := scope.ID
	return &v
}

func bonusScopePlatformPtr(scope *service.BonusScope) *string {
	if scope == nil || scope.Type != service.BonusScopePlatform || scope.Platform == "" {
		return nil
	}
	v := scope.Platform
	return &v
}

func bonusScopeFromColumns(scopeType *string, scopeID *int64, platform *string) *service.BonusScope {
	if scopeType == nil || strings.TrimSpace(*scopeType) == "" {
		return nil
	}
	out := service.BonusScope{Type: *scopeType}
	if scopeID != nil {
		out.ID = *scopeID
	}
	if platform != nil {
		out.Platform = *platform
	}
	out = out.Normalize()
	return &out
}
