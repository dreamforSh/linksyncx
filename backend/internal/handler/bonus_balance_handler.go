package handler

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// BonusBalanceHandler 用户端：查看自己的渠道专用赠送余额与流水。
type BonusBalanceHandler struct {
	bonusService *service.BonusBalanceService
}

// NewBonusBalanceHandler 创建用户端赠送余额处理器。
func NewBonusBalanceHandler(bonusService *service.BonusBalanceService) *BonusBalanceHandler {
	return &BonusBalanceHandler{bonusService: bonusService}
}

// Overview GET /user/bonus-balances
func (h *BonusBalanceHandler) Overview(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	overview, err := h.bonusService.Overview(c.Request.Context(), subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.BonusBalanceOverviewFromService(overview, time.Now(), false))
}

// Logs GET /user/bonus-balances/logs
func (h *BonusBalanceHandler) Logs(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	page, pageSize := response.ParsePagination(c)
	filter := service.BonusBalanceLogFilter{Type: strings.TrimSpace(c.Query("type"))}
	logs, result, err := h.bonusService.ListLogs(c.Request.Context(), subject.UserID, filter, pagination.PaginationParams{Page: page, PageSize: pageSize})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, dto.BonusBalanceLogsFromService(logs, false), result.Total, page, pageSize)
}
