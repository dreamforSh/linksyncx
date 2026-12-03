package dto

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// BonusBalance 一笔渠道专用赠送余额。
type BonusBalance struct {
	ID           int64      `json:"id"`
	UserID       int64      `json:"user_id"`
	ScopeType    string     `json:"scope_type"`
	ScopeID      int64      `json:"scope_id,omitempty"`
	Platform     string     `json:"platform,omitempty"`
	ScopeName    string     `json:"scope_name"`
	ScopeMissing bool       `json:"scope_missing,omitempty"`
	Amount       float64    `json:"amount"`
	Remaining    float64    `json:"remaining"`
	Status       string     `json:"status"`
	ExpiresAt    *time.Time `json:"expires_at"`
	Source       string     `json:"source"`
	SourceRef    string     `json:"source_ref,omitempty"`
	Notes        string     `json:"notes,omitempty"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	ExpiredAt    *time.Time `json:"expired_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// BonusBalanceScopeSummary 某个范围下当前可用的赠送余额汇总。
type BonusBalanceScopeSummary struct {
	ScopeType     string     `json:"scope_type"`
	ScopeID       int64      `json:"scope_id,omitempty"`
	Platform      string     `json:"platform,omitempty"`
	ScopeName     string     `json:"scope_name"`
	ScopeMissing  bool       `json:"scope_missing,omitempty"`
	Remaining     float64    `json:"remaining"`
	Count         int        `json:"count"`
	NextExpiresAt *time.Time `json:"next_expires_at"`
}

// BonusBalanceOverview 用户的赠送余额总览。
type BonusBalanceOverview struct {
	TotalRemaining float64                    `json:"total_remaining"`
	Scopes         []BonusBalanceScopeSummary `json:"scopes"`
	Balances       []BonusBalance             `json:"balances"`
}

// BonusBalanceLog 赠送余额流水。
type BonusBalanceLog struct {
	ID             int64     `json:"id"`
	BonusBalanceID int64     `json:"bonus_balance_id"`
	Type           string    `json:"type"`
	Amount         float64   `json:"amount"`
	RemainingAfter float64   `json:"remaining_after"`
	RequestID      string    `json:"request_id,omitempty"`
	APIKeyID       *int64    `json:"api_key_id,omitempty"`
	OperatorID     *int64    `json:"operator_id,omitempty"`
	Notes          string    `json:"notes,omitempty"`
	ScopeType      string    `json:"scope_type"`
	ScopeID        int64     `json:"scope_id,omitempty"`
	Platform       string    `json:"platform,omitempty"`
	ScopeName      string    `json:"scope_name"`
	CreatedAt      time.Time `json:"created_at"`
}

// BonusBalanceFromService 转换一笔赠送余额；includeAdmin 为 false 时隐藏备注与来源单号。
func BonusBalanceFromService(b *service.BonusBalance, now time.Time, includeAdmin bool) BonusBalance {
	out := BonusBalance{
		ID:           b.ID,
		UserID:       b.UserID,
		ScopeType:    b.Scope.Type,
		ScopeID:      b.Scope.ID,
		Platform:     b.Scope.Platform,
		ScopeName:    b.ScopeName,
		ScopeMissing: b.ScopeMissing,
		Amount:       b.Amount,
		Remaining:    b.Remaining,
		Status:       b.Status(now),
		ExpiresAt:    b.ExpiresAt,
		Source:       b.Source,
		RevokedAt:    b.RevokedAt,
		ExpiredAt:    b.ExpiredAt,
		CreatedAt:    b.CreatedAt,
	}
	if includeAdmin {
		out.SourceRef = b.SourceRef
		out.Notes = b.Notes
	}
	return out
}

// BonusBalanceOverviewFromService 转换总览。
func BonusBalanceOverviewFromService(o *service.BonusBalanceOverview, now time.Time, includeAdmin bool) BonusBalanceOverview {
	out := BonusBalanceOverview{Scopes: []BonusBalanceScopeSummary{}, Balances: []BonusBalance{}}
	if o == nil {
		return out
	}
	out.TotalRemaining = o.TotalRemaining
	for _, s := range o.Scopes {
		out.Scopes = append(out.Scopes, BonusBalanceScopeSummary{
			ScopeType:     s.Scope.Type,
			ScopeID:       s.Scope.ID,
			Platform:      s.Scope.Platform,
			ScopeName:     s.ScopeName,
			ScopeMissing:  s.ScopeMissing,
			Remaining:     s.Remaining,
			Count:         s.Count,
			NextExpiresAt: s.NextExpiresAt,
		})
	}
	for i := range o.Balances {
		out.Balances = append(out.Balances, BonusBalanceFromService(&o.Balances[i], now, includeAdmin))
	}
	return out
}

// BonusBalanceLogsFromService 转换流水；includeAdmin 为 false 时隐藏操作人与备注。
func BonusBalanceLogsFromService(logs []service.BonusBalanceLog, includeAdmin bool) []BonusBalanceLog {
	out := make([]BonusBalanceLog, 0, len(logs))
	for i := range logs {
		l := &logs[i]
		item := BonusBalanceLog{
			ID:             l.ID,
			BonusBalanceID: l.BonusBalanceID,
			Type:           l.Type,
			Amount:         l.Amount,
			RemainingAfter: l.RemainingAfter,
			RequestID:      l.RequestID,
			APIKeyID:       l.APIKeyID,
			ScopeType:      l.Scope.Type,
			ScopeID:        l.Scope.ID,
			Platform:       l.Scope.Platform,
			ScopeName:      l.ScopeName,
			CreatedAt:      l.CreatedAt,
		}
		if includeAdmin {
			item.OperatorID = l.OperatorID
			item.Notes = l.Notes
		}
		out = append(out, item)
	}
	return out
}
