package routes

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Antigravity 原生 v1internal 入口：根路径与 /antigravity 前缀都要注册，且中间件链与
// /antigravity/v1beta 一致（Google 鉴权之后挂白名单，强制 antigravity 平台）。
func TestGatewayRoutesAntigravityV1InternalRegistered(t *testing.T) {
	router := newGatewayRoutesTestRouterWithGroup(allowlistGroup(service.PlatformAntigravity, false))
	for _, path := range []string{
		"/v1internal:streamGenerateContent",
		"/v1internal:generateContent",
		"/antigravity/v1internal:streamGenerateContent",
	} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"gemini-4-neon","request":{"contents":[]}}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.NotEqual(t, http.StatusNotFound, w.Code, "%s must be routed, got: %s", path, w.Body.String())
		require.Contains(t, w.Body.String(), `"error"`, path)
	}

	source, err := os.ReadFile("gateway.go")
	require.NoError(t, err)
	chain := regexp.MustCompile(regexp.QuoteMeta(`middleware.ForcePlatform(service.PlatformAntigravity),
		middleware.APIKeyAuthWithSubscriptionGoogle(apiKeyService, subscriptionService, cfg),
		groupModelAllowlist, rejectConflictingFields,
		requireGroupGoogle,
		h.GroupManagement.GatewayGuard(middleware.GoogleErrorWriter),
		h.Gateway.AntigravityV1Internal,`))
	require.Regexp(t, chain, string(source))
}

func TestGatewayRoutesV1InternalParamMatchesHandler(t *testing.T) {
	source, err := os.ReadFile("gateway.go")
	require.NoError(t, err)
	require.Contains(t, string(source), `"/v1internal:`+handler.AntigravityV1InternalActionParam+`"`)
}
