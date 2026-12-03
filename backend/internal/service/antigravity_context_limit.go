package service

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// App 形态（Antigravity 桌面应用 / Hub）的上下文上限：512k token。
//
// 网关原本没有本地上下文预检，超长请求由上游返回 "prompt is too long" 后透传（antigravityPassthroughErrorMessages）。
// App 形态按同样的错误形态在本地拒绝：估算封装后请求里的文本 token（与 countTokens 估算同一算法，只计文本，
// 宁可低估也不误拒），超过上限时不再发往上游。CLI 形态不额外限制，沿用模型自身的上下文上限。

// antigravityContextOverflow 返回估算 token 数与上限；未超限（或账号不限制）时 exceeded=false。
func antigravityContextOverflow(account *Account, wrappedBody []byte) (estimated, limit int, exceeded bool) {
	if account == nil {
		return 0, 0, false
	}
	limit = account.AntigravityContextTokenLimit()
	if limit <= 0 {
		return 0, limit, false
	}
	request := gjson.GetBytes(wrappedBody, "request")
	if !request.Exists() {
		return 0, limit, false
	}
	estimated = estimateGeminiCountTokens([]byte(request.Raw))
	return estimated, limit, estimated > limit
}

// rejectAntigravityClaudeContextOverflow 以 Anthropic 格式拒绝超出 App 形态上下文上限的请求（与上游错误文本一致）。
func (s *AntigravityGatewayService) rejectAntigravityClaudeContextOverflow(c *gin.Context, account *Account, wrappedBody []byte) (bool, error) {
	estimated, limit, exceeded := antigravityContextOverflow(account, wrappedBody)
	if !exceeded {
		return false, nil
	}
	return true, s.writeClaudeError(c, http.StatusBadRequest, "invalid_request_error",
		fmt.Sprintf("prompt is too long: %d tokens > %d maximum", estimated, limit))
}

// rejectAntigravityGoogleContextOverflow 以 Google 格式拒绝超出 App 形态上下文上限的请求。
func (s *AntigravityGatewayService) rejectAntigravityGoogleContextOverflow(c *gin.Context, account *Account, wrappedBody []byte) (bool, error) {
	estimated, limit, exceeded := antigravityContextOverflow(account, wrappedBody)
	if !exceeded {
		return false, nil
	}
	return true, s.writeGoogleError(c, http.StatusBadRequest,
		fmt.Sprintf("The input token count (%d) exceeds the maximum number of tokens allowed (%d).", estimated, limit))
}

// rejectAntigravityCompatContextOverflow 以 OpenAI 兼容格式拒绝超出 App 形态上下文上限的请求。
func (s *AntigravityGatewayService) rejectAntigravityCompatContextOverflow(c *gin.Context, account *Account, wrappedBody []byte) (bool, error) {
	estimated, limit, exceeded := antigravityContextOverflow(account, wrappedBody)
	if !exceeded {
		return false, nil
	}
	return true, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error",
		fmt.Sprintf("prompt is too long: %d tokens > %d maximum", estimated, limit))
}
