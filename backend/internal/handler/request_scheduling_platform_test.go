package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRequestSchedulingPlatformPrefersForcedPlatform(t *testing.T) {
	gin.SetMode(gin.TestMode)
	apiKey := &service.APIKey{Group: &service.Group{Platform: service.PlatformGemini}}

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	require.Equal(t, service.PlatformGemini, requestSchedulingPlatform(c, apiKey))

	// /antigravity/v1/chat/completions：Gemini 分组的 key 也只调度 Antigravity 账号，
	// handler 的账号过滤必须与调度层（ctxkey.ForcePlatform）一致。
	c, _ = gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/antigravity/v1/chat/completions", nil)
	middleware2.ForcePlatform(service.PlatformAntigravity)(c)
	require.Equal(t, service.PlatformAntigravity, c.Request.Context().Value(ctxkey.ForcePlatform))
	require.Equal(t, service.PlatformAntigravity, requestSchedulingPlatform(c, apiKey))

	c, _ = gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(context.Background())
	require.Equal(t, "", requestSchedulingPlatform(c, nil))
}
