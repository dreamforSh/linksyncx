package admin

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// BonusBalanceHandler 管理端：用户的渠道专用赠送余额。
type BonusBalanceHandler struct {
	bonusService *service.BonusBalanceService
}

// NewBonusBalanceHandler 创建管理端赠送余额处理器。
func NewBonusBalanceHandler(bonusService *service.BonusBalanceService) *BonusBalanceHandler {
	return &BonusBalanceHandler{bonusService: bonusService}
}

// GrantBonusBalanceRequest 发放赠送余额。
type GrantBonusBalanceRequest struct {
	ScopeType string  `json:"scope_type" binding:"required,oneof=channel group platform"`
	ScopeID   int64   `json:"scope_id"`
	Platform  string  `json:"platform"`
	Amount    float64 `json:"amount" binding:"required,gt=0"`
	// ExpiresAt 与 ExpiresInDays 二选一；都不传表示不过期。
	ExpiresAt     *time.Time `json:"expires_at"`
	ExpiresInDays *int       `json:"expires_in_days" binding:"omitempty,min=1,max=3650"`
	Notes         string     `json:"notes" binding:"max=500"`
}

// RevokeBonusBalanceRequest 扣回赠送余额；amount 省略或为 0 表示扣回全部剩余。
type RevokeBonusBalanceRequest struct {
	Amount float64 `json:"amount" binding:"min=0"`
	Notes  string  `json:"notes" binding:"max=500"`
}

func parseUserIDParam(c *gin.Context) (int64, bool) {
	userID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || userID <= 0 {
		response.BadRequest(c, "Invalid user ID")
		return 0, false
	}
	return userID, true
}

func operatorIDFromContext(c *gin.Context) *int64 {
	if subject, ok := middleware2.GetAuthSubjectFromContext(c); ok && subject.UserID > 0 {
		id := subject.UserID
		return &id
	}
	return nil
}

// Overview 用户赠送余额总览（按范围汇总 + 全部记录）。
// GET /api/v1/admin/users/:id/bonus-balances
func (h *BonusBalanceHandler) Overview(c *gin.Context) {
	userID, ok := parseUserIDParam(c)
	if !ok {
		return
	}
	overview, err := h.bonusService.Overview(c.Request.Context(), userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.BonusBalanceOverviewFromService(overview, time.Now(), true))
}

// Grant 发放赠送余额。
// POST /api/v1/admin/users/:id/bonus-balances
func (h *BonusBalanceHandler) Grant(c *gin.Context) {
	userID, ok := parseUserIDParam(c)
	if !ok {
		return
	}
	var req GrantBonusBalanceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	expiresAt := req.ExpiresAt
	if req.ExpiresInDays != nil {
		t := time.Now().AddDate(0, 0, *req.ExpiresInDays)
		expiresAt = &t
	}
	operator := operatorIDFromContext(c)
	payload := struct {
		UserID int64                    `json:"user_id"`
		Body   GrantBonusBalanceRequest `json:"body"`
	}{UserID: userID, Body: req}
	executeAdminIdempotentJSON(c, "admin.users.bonus_balance.grant", payload, service.DefaultWriteIdempotencyTTL(), func(ctx context.Context) (any, error) {
		b, err := h.bonusService.Grant(ctx, service.BonusGrantInput{
			UserID:     userID,
			Scope:      service.BonusScope{Type: req.ScopeType, ID: req.ScopeID, Platform: req.Platform},
			Amount:     req.Amount,
			ExpiresAt:  expiresAt,
			Source:     service.BonusSourceAdmin,
			Notes:      strings.TrimSpace(req.Notes),
			OperatorID: operator,
		})
		if err != nil {
			return nil, err
		}
		return dto.BonusBalanceFromService(b, time.Now(), true), nil
	})
}

// Revoke 扣回赠送余额。
// POST /api/v1/admin/users/:id/bonus-balances/:bonus_id/revoke
func (h *BonusBalanceHandler) Revoke(c *gin.Context) {
	userID, ok := parseUserIDParam(c)
	if !ok {
		return
	}
	bonusID, err := strconv.ParseInt(c.Param("bonus_id"), 10, 64)
	if err != nil || bonusID <= 0 {
		response.BadRequest(c, "Invalid bonus balance ID")
		return
	}
	var req RevokeBonusBalanceRequest
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			response.BadRequest(c, "Invalid request: "+err.Error())
			return
		}
	}
	operator := operatorIDFromContext(c)
	payload := struct {
		UserID  int64                     `json:"user_id"`
		BonusID int64                     `json:"bonus_id"`
		Body    RevokeBonusBalanceRequest `json:"body"`
	}{UserID: userID, BonusID: bonusID, Body: req}
	executeAdminIdempotentJSON(c, "admin.users.bonus_balance.revoke", payload, service.DefaultWriteIdempotencyTTL(), func(ctx context.Context) (any, error) {
		b, revoked, err := h.bonusService.Revoke(ctx, userID, bonusID, req.Amount, operator, strings.TrimSpace(req.Notes))
		if err != nil {
			return nil, err
		}
		return gin.H{
			"bonus_balance":  dto.BonusBalanceFromService(b, time.Now(), true),
			"revoked_amount": revoked,
		}, nil
	})
}

// Logs 赠送余额流水（可按 bonus_balance_id / type 过滤）。
// GET /api/v1/admin/users/:id/bonus-balances/logs
func (h *BonusBalanceHandler) Logs(c *gin.Context) {
	userID, ok := parseUserIDParam(c)
	if !ok {
		return
	}
	page, pageSize := response.ParsePagination(c)
	filter := service.BonusBalanceLogFilter{Type: strings.TrimSpace(c.Query("type"))}
	if raw := strings.TrimSpace(c.Query("bonus_balance_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "Invalid bonus_balance_id")
			return
		}
		filter.BonusBalanceID = id
	}
	logs, result, err := h.bonusService.ListLogs(c.Request.Context(), userID, filter, pagination.PaginationParams{Page: page, PageSize: pageSize})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, dto.BonusBalanceLogsFromService(logs, true), result.Total, page, pageSize)
}

// bonusScopeFromRequest 把请求里的三列赠送范围组装成 BonusScope；类型为空时返回 nil（通用余额）。
func bonusScopeFromRequest(scopeType string, scopeID int64, platform string) *service.BonusScope {
	scopeType = strings.TrimSpace(scopeType)
	if scopeType == "" {
		return nil
	}
	scope := service.BonusScope{Type: scopeType, ID: scopeID, Platform: platform}.Normalize()
	return &scope
}
