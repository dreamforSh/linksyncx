package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestParseAntigravityV1InternalRequest(t *testing.T) {
	// 真实客户端线格式（agy 1.5.x / Antigravity App）：外层 model/project/requestId，内层 Gemini 请求。
	body := []byte(`{"project":"client-project","requestId":"agent/1/2","model":"gemini-4-neon-high","userAgent":"antigravity","requestType":"agent","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"includeThoughts":true,"thinkingBudget":8192}},"sessionId":"123"}}`)
	model, inner, msg := parseAntigravityV1InternalRequest(body)
	require.Empty(t, msg)
	require.Equal(t, "gemini-4-neon-high", model)
	require.JSONEq(t, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"includeThoughts":true,"thinkingBudget":8192}},"sessionId":"123"}`, string(inner))
	require.NotContains(t, string(inner), "client-project", "client project must never reach upstream")

	// countTokens 可能只在内层写 models/ 前缀的模型名。
	model, _, msg = parseAntigravityV1InternalRequest([]byte(`{"request":{"model":"models/gemini-4-carbon","contents":[]}}`))
	require.Empty(t, msg)
	require.Equal(t, "gemini-4-carbon", model)

	for _, bad := range []string{``, `not json`, `{"model":"gemini-4-neon"}`, `{"request":{"contents":[]}}`, `{"model":"../x","request":{}}`, `{"model":"a:b","request":{}}`} {
		_, _, msg = parseAntigravityV1InternalRequest([]byte(bad))
		require.NotEmpty(t, msg, bad)
	}
}

func TestAntigravityV1InternalEndpoints(t *testing.T) {
	require.Equal(t, "/v1internal:streamGenerateContent", NormalizeInboundEndpoint("/antigravity/v1internal:streamGenerateContent"))
	require.Equal(t, "/v1internal:generateContent", NormalizeInboundEndpoint("/v1internal:generateContent"))
	require.Equal(t, EndpointAntigravityGenerateContent, DeriveUpstreamEndpoint("/v1internal:generateContent", "/v1internal:generateContent", service.PlatformAntigravity))

	oauth := &service.Account{Platform: service.PlatformAntigravity, Type: service.AccountTypeOAuth}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1internal:generateContent", nil)
	service.MarkAntigravityV1InternalWire(c)
	require.Equal(t, EndpointAntigravityGenerateContent, beginAntigravityTextRoute(c, oauth, "gemini-4-carbon"))
	finishAntigravityTextRoute(c, oauth, &service.ForwardResult{UpstreamModel: "gemini-4-carbon-high"})
	require.Equal(t, EndpointAntigravityGenerateContent, GetUpstreamEndpoint(c, oauth.Platform))
	require.Equal(t, "gemini-4-carbon-high", c.GetString(service.OpsUpstreamModelKey))
}

func TestAntigravityV1InternalHandlerUnwrapsIntoGeminiNative(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &GatewayHandler{}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1internal:loadCodeAssist", strings.NewReader(`{}`))
	c.Params = gin.Params{{Key: AntigravityV1InternalActionParam, Value: ":loadCodeAssist"}}
	h.AntigravityV1Internal(c)
	require.Equal(t, http.StatusNotFound, w.Code)

	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1internal:streamGenerateContent", strings.NewReader(`{"model":"gemini-4-neon","project":"p","request":{"contents":[]}}`))
	c.Params = gin.Params{{Key: AntigravityV1InternalActionParam, Value: ":streamGenerateContent"}}
	h.AntigravityV1Internal(c)
	// 没有 API Key 上下文：交给 /v1beta 链路后按 Google 格式拒绝，证明已完成解包与转交。
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Equal(t, "/gemini-4-neon:streamGenerateContent", c.Param("modelAction"))
	require.True(t, service.IsAntigravityV1InternalWire(c))
	inner, err := io.ReadAll(c.Request.Body)
	require.NoError(t, err)
	require.JSONEq(t, `{"contents":[]}`, string(inner))
}
