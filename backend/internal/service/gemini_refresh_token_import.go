package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// Gemini 账号的 refresh token 导入：管理员粘贴 refresh token（或 Gemini CLI oauth_creds.json、
// 各类管理工具导出的 JSON，由前端解析出 refresh token / project_id），网关用对应 OAuth 客户端刷新出
// access token，再走与授权码登录完全相同的账号类型识别（project_id / tier），返回 GeminiTokenInfo。

// geminiUserInfoURL 是 gemini-cli 登录后缓存账号邮箱用的 userinfo 端点。
var geminiUserInfoURL = "https://www.googleapis.com/oauth2/v2/userinfo"

// geminiUserInfoClient 构造 userinfo 请求的客户端（走账号代理，校验解析 IP）；测试可替换。
var geminiUserInfoClient = func(proxyURL string) (*http.Client, error) {
	return httpclient.GetClient(httpclient.Options{
		ProxyURL:           strings.TrimSpace(proxyURL),
		Timeout:            20 * time.Second,
		ValidateResolvedIP: true,
	})
}

// GeminiRefreshTokenInput 是 refresh token 导入的入参。
type GeminiRefreshTokenInput struct {
	RefreshToken string
	OAuthType    string // code_assist / google_one / ai_studio，空值按 google_one
	ProjectID    string // 可选：导入文件里带的 GCP 项目；为空时自动探测
	TierID       string // 可选：自动识别失败时使用的 tier
	ProxyID      *int64
}

const maxGeminiRefreshTokenLength = 4096

// ValidateRefreshToken 校验 refresh token 并返回完整的账号凭据信息（含邮箱）。
func (s *GeminiOAuthService) ValidateRefreshToken(ctx context.Context, input *GeminiRefreshTokenInput) (*GeminiTokenInfo, error) {
	if input == nil {
		return nil, infraerrors.New(http.StatusBadRequest, "GEMINI_REFRESH_TOKEN_REQUIRED", "refresh_token is required")
	}
	refreshToken := strings.TrimSpace(input.RefreshToken)
	if refreshToken == "" {
		return nil, infraerrors.New(http.StatusBadRequest, "GEMINI_REFRESH_TOKEN_REQUIRED", "refresh_token is required")
	}
	if len(refreshToken) > maxGeminiRefreshTokenLength || strings.ContainsAny(refreshToken, " \t\r\n") {
		return nil, infraerrors.New(http.StatusBadRequest, "GEMINI_REFRESH_TOKEN_INVALID", "refresh_token format is invalid")
	}

	oauthType := strings.ToLower(strings.TrimSpace(input.OAuthType))
	if oauthType == "" {
		oauthType = "google_one"
	}
	switch oauthType {
	case "code_assist", "google_one":
	case "ai_studio":
		effectiveCfg, err := geminicli.EffectiveOAuthConfig(geminicli.OAuthConfig{
			ClientID:     s.cfg.Gemini.OAuth.ClientID,
			ClientSecret: s.cfg.Gemini.OAuth.ClientSecret,
			Scopes:       s.cfg.Gemini.OAuth.Scopes,
		}, "ai_studio")
		if err != nil {
			return nil, err
		}
		if effectiveCfg.ClientID == geminicli.GeminiCLIOAuthClientID {
			return nil, infraerrors.New(http.StatusBadRequest, "GEMINI_AI_STUDIO_CLIENT_REQUIRED",
				"AI Studio refresh tokens require the custom OAuth client configured in GEMINI_OAUTH_CLIENT_ID / GEMINI_OAUTH_CLIENT_SECRET")
		}
	default:
		return nil, infraerrors.New(http.StatusBadRequest, "GEMINI_OAUTH_TYPE_INVALID",
			"oauth_type must be 'code_assist', 'google_one', or 'ai_studio'")
	}

	projectID := strings.TrimSpace(input.ProjectID)
	if len(projectID) > 128 || strings.ContainsAny(projectID, " \t\r\n\"\\/") {
		return nil, infraerrors.New(http.StatusBadRequest, "GEMINI_PROJECT_ID_INVALID", "project_id format is invalid")
	}
	if err := validateTierID(strings.TrimSpace(input.TierID)); err != nil {
		return nil, infraerrors.New(http.StatusBadRequest, "GEMINI_TIER_ID_INVALID", err.Error())
	}

	// fail-closed：选了代理但解析失败时报错，绝不直连。
	proxyURL, err := resolveProxyURLByID(ctx, s.proxyRepo, input.ProxyID)
	if err != nil {
		return nil, err
	}

	// 单次刷新：导入是交互操作，invalid_grant 等错误应立即反馈而不是退避重试。
	tokenResp, err := s.oauthClient.RefreshToken(ctx, oauthType, refreshToken, proxyURL)
	if err != nil {
		return nil, infraerrors.Newf(http.StatusBadRequest, "GEMINI_REFRESH_TOKEN_REJECTED", "refresh token rejected: %v", err)
	}
	if strings.TrimSpace(tokenResp.AccessToken) == "" {
		return nil, infraerrors.New(http.StatusBadGateway, "GEMINI_REFRESH_TOKEN_EMPTY", "token endpoint returned no access_token")
	}
	// Google 刷新响应通常不回 refresh_token，沿用导入的那一个。
	if strings.TrimSpace(tokenResp.RefreshToken) == "" {
		tokenResp.RefreshToken = refreshToken
	}

	fallbackTierID := canonicalGeminiTierIDForOAuthType(oauthType, input.TierID)
	info, err := s.resolveGeminiTokenInfo(ctx, tokenResp, oauthType, projectID, fallbackTierID, proxyURL)
	if err != nil {
		return nil, infraerrors.Newf(http.StatusBadRequest, "GEMINI_ACCOUNT_DETECTION_FAILED", "%v", err)
	}

	if email, err := fetchGeminiUserEmail(ctx, tokenResp.AccessToken, proxyURL); err != nil {
		logger.LegacyPrintf("service.gemini_oauth", "[GeminiOAuth] userinfo lookup failed during refresh token import: %v", err)
	} else {
		info.Email = email
	}
	return info, nil
}

// fetchGeminiUserEmail 读取账号邮箱（用于命名），请求头与 gemini-cli（undici fetch）一致。
func fetchGeminiUserEmail(ctx context.Context, accessToken, proxyURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, geminiUserInfoURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "*")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("User-Agent", "node")

	client, err := geminiUserInfoClient(proxyURL)
	if err != nil {
		return "", fmt.Errorf("create http client failed: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("userinfo status %d", resp.StatusCode)
	}
	var out struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.Email), nil
}
