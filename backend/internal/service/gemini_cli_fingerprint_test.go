//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func geminiOAuthAccount(id int64, creds map[string]any) *Account {
	return &Account{
		ID:          id,
		Platform:    PlatformGemini,
		Type:        AccountTypeOAuth,
		Credentials: creds,
		CreatedAt:   time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC),
	}
}

func TestGeminiCLIDeviceIsStablePerAccountAndHonorsPinnedProfile(t *testing.T) {
	a := geminiOAuthAccount(7, map[string]any{})
	d1, d2 := a.GeminiCLIDevice(), a.GeminiCLIDevice()
	require.Equal(t, d1, d2)
	require.Contains(t, []string{"win32", "darwin", "linux"}, d1.Platform)
	require.Regexp(t, `^\d{2}\.\d+\.\d+$`, d1.NodeVersion)

	// 不同账号呈现不同设备（Node 版本 + 平台组合在足够多账号里不应全部相同）。
	seen := map[geminicli.Device]struct{}{}
	for id := int64(1); id <= 40; id++ {
		seen[geminiOAuthAccount(id, map[string]any{}).GeminiCLIDevice()] = struct{}{}
	}
	require.Greater(t, len(seen), 5)

	pinned := geminiOAuthAccount(7, map[string]any{"device_os": "linux", "device_arch": "ARM64"})
	d := pinned.GeminiCLIDevice()
	require.Equal(t, "linux", d.Platform)
	require.Equal(t, "arm64", d.Arch)
	require.Equal(t, d1.NodeVersion, d.NodeVersion, "Node version stays derived from the account")

	// Windows/arm64 不在官方枚举里，视为未钉住。
	bad := geminiOAuthAccount(7, map[string]any{"device_os": "Windows", "device_arch": "arm64"})
	require.Equal(t, DeviceProfile{}, bad.GeminiCLIDeviceProfile())

	apiKey := &Account{ID: 7, Platform: PlatformGemini, Type: AccountTypeAPIKey}
	require.Equal(t, geminicli.DefaultDevice, apiKey.GeminiCLIDevice())
}

func TestNewGeminiCodeAssistRequestWireShape(t *testing.T) {
	account := geminiOAuthAccount(11, map[string]any{"device_os": "MacOS", "device_arch": "arm64"})
	inner := []byte(`{"generationConfig":{"temperature":0.2},"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`)
	req, err := newGeminiCodeAssistRequest(context.Background(), account,
		"https://cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse", "ya29.at", "gemini-2.5-pro", "proj-9", inner, true)
	require.NoError(t, err)

	require.Equal(t, "Bearer ya29.at", req.Header.Get("Authorization"))
	require.Equal(t, "*/*", req.Header.Get("Accept"))
	require.Equal(t, "gzip, deflate, br", req.Header.Get("Accept-Encoding"))
	require.True(t, strings.HasPrefix(req.Header.Get("User-Agent"), "GeminiCLI-tui/"+geminicli.EffectiveCLIVersion()+"/gemini-2.5-pro (darwin; arm64; terminal) google-api-nodejs-client/"))
	require.Regexp(t, `^gl-node/\d{2}\.\d+\.\d+$`, req.Header.Get("X-Goog-Api-Client"))
	ua := strings.ToLower(req.Header.Get("User-Agent"))
	require.NotContains(t, ua, "sub2api")
	require.NotContains(t, ua, "linksync")

	body, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, "gemini-2.5-pro", gjson.GetBytes(body, "model").String())
	require.Equal(t, "proj-9", gjson.GetBytes(body, "project").String())
	sessionID := gjson.GetBytes(body, "request.session_id").String()
	require.NotEmpty(t, sessionID)
	require.Equal(t, sessionID+"########1", gjson.GetBytes(body, "user_prompt_id").String())
	require.Equal(t, []string{"contents", "generationConfig", "session_id"}, objectKeys(gjson.GetBytes(body, "request").Raw))

	// 非流式请求 Accept 为 application/json。
	req, err = newGeminiCodeAssistRequest(context.Background(), account, "https://example.invalid/x", "t", "m", "p", inner, false)
	require.NoError(t, err)
	require.Equal(t, "application/json", req.Header.Get("Accept"))

	_, err = newGeminiCodeAssistRequest(context.Background(), account, "https://example.invalid/x", "t", "m", "p", []byte(`not json`), false)
	require.Error(t, err)
}

func objectKeys(raw string) []string {
	var keys []string
	gjson.Parse(raw).ForEach(func(k, _ gjson.Result) bool {
		keys = append(keys, k.String())
		return true
	})
	return keys
}

func TestNormalizeDeviceProfileCredentialsAcceptsGeminiOAuth(t *testing.T) {
	next := map[string]any{"device_os": "macos", "device_arch": "ARM64"}
	require.NoError(t, NormalizeDeviceProfileCredentials(PlatformGemini, AccountTypeOAuth, nil, next))
	require.Equal(t, "MacOS", next["device_os"])
	require.Equal(t, "arm64", next["device_arch"])

	err := NormalizeDeviceProfileCredentials(PlatformGemini, AccountTypeOAuth, nil, map[string]any{"device_os": "Windows", "device_arch": "arm64"})
	requireApplicationErrorReason(t, err, deviceProfileErrorCode)
	err = NormalizeDeviceProfileCredentials(PlatformGemini, AccountTypeOAuth, nil, map[string]any{"user_agent": "GeminiCLI/1.0.0"})
	requireApplicationErrorReason(t, err, deviceProfileErrorCode)
	err = NormalizeDeviceProfileCredentials(PlatformGemini, AccountTypeAPIKey, nil, map[string]any{"device_os": "Linux"})
	requireApplicationErrorReason(t, err, deviceProfileErrorCode)
}

func TestGeminiValidateRefreshTokenRunsAccountDetection(t *testing.T) {
	userinfo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer ya29.fresh", r.Header.Get("Authorization"))
		require.Equal(t, "node", r.Header.Get("User-Agent"))
		_ = json.NewEncoder(w).Encode(map[string]any{"email": "user@example.com"})
	}))
	defer userinfo.Close()
	prevURL, prevClient := geminiUserInfoURL, geminiUserInfoClient
	geminiUserInfoURL = userinfo.URL
	geminiUserInfoClient = func(string) (*http.Client, error) { return userinfo.Client(), nil }
	defer func() { geminiUserInfoURL, geminiUserInfoClient = prevURL, prevClient }()

	var refreshedWith, refreshedType string
	client := &mockGeminiOAuthClient{refreshTokenFunc: func(_ context.Context, oauthType, refreshToken, _ string) (*geminicli.TokenResponse, error) {
		refreshedWith, refreshedType = refreshToken, oauthType
		return &geminicli.TokenResponse{AccessToken: "ya29.fresh", TokenType: "Bearer", ExpiresIn: 3600}, nil
	}}
	var loadReq *geminicli.LoadCodeAssistRequest
	codeAssist := &mockGeminiCodeAssistClient{loadCodeAssistFunc: func(_ context.Context, _ string, _ string, req *geminicli.LoadCodeAssistRequest) (*geminicli.LoadCodeAssistResponse, error) {
		loadReq = req
		return &geminicli.LoadCodeAssistResponse{
			CurrentTier:             &geminicli.TierInfo{ID: "standard-tier"},
			CloudAICompanionProject: "auto-proj",
		}, nil
	}}
	svc := NewGeminiOAuthService(nil, client, codeAssist, nil, &config.Config{})
	defer svc.Stop()

	info, err := svc.ValidateRefreshToken(context.Background(), &GeminiRefreshTokenInput{RefreshToken: " 1//0gRT ", OAuthType: "code_assist"})
	require.NoError(t, err)
	require.Equal(t, "1//0gRT", refreshedWith)
	require.Equal(t, "code_assist", refreshedType)
	require.Nil(t, loadReq, "nil request means the official default loadCodeAssist body")
	require.Equal(t, "1//0gRT", info.RefreshToken, "refresh responses omit refresh_token; the imported one is kept")
	require.Equal(t, "auto-proj", info.ProjectID)
	require.Equal(t, GeminiTierGCPStandard, info.TierID)
	require.Equal(t, "code_assist", info.OAuthType)
	require.Equal(t, "user@example.com", info.Email)
	require.Greater(t, info.ExpiresAt, time.Now().Unix())
}

func TestGeminiValidateRefreshTokenRejectsBadInput(t *testing.T) {
	svc := NewGeminiOAuthService(nil, &mockGeminiOAuthClient{}, nil, nil, &config.Config{})
	defer svc.Stop()
	ctx := context.Background()

	_, err := svc.ValidateRefreshToken(ctx, &GeminiRefreshTokenInput{RefreshToken: "  "})
	requireApplicationErrorReason(t, err, "GEMINI_REFRESH_TOKEN_REQUIRED")
	_, err = svc.ValidateRefreshToken(ctx, &GeminiRefreshTokenInput{RefreshToken: "a b"})
	requireApplicationErrorReason(t, err, "GEMINI_REFRESH_TOKEN_INVALID")
	_, err = svc.ValidateRefreshToken(ctx, &GeminiRefreshTokenInput{RefreshToken: "rt", OAuthType: "vertex"})
	requireApplicationErrorReason(t, err, "GEMINI_OAUTH_TYPE_INVALID")
	_, err = svc.ValidateRefreshToken(ctx, &GeminiRefreshTokenInput{RefreshToken: "rt", ProjectID: "bad project"})
	requireApplicationErrorReason(t, err, "GEMINI_PROJECT_ID_INVALID")
	// AI Studio 需要自定义 OAuth 客户端；默认配置只有内置 Gemini CLI 客户端。
	_, err = svc.ValidateRefreshToken(ctx, &GeminiRefreshTokenInput{RefreshToken: "rt", OAuthType: "ai_studio"})
	require.Error(t, err)

	rejecting := NewGeminiOAuthService(nil, &mockGeminiOAuthClient{refreshTokenFunc: func(context.Context, string, string, string) (*geminicli.TokenResponse, error) {
		return nil, io.ErrUnexpectedEOF
	}}, nil, nil, &config.Config{})
	defer rejecting.Stop()
	_, err = rejecting.ValidateRefreshToken(ctx, &GeminiRefreshTokenInput{RefreshToken: "rt"})
	requireApplicationErrorReason(t, err, "GEMINI_REFRESH_TOKEN_REJECTED")
}
