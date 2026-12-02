// Package antigravity provides a client for the Antigravity API.
package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/http2"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httpwire"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyutil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
)

// ForbiddenError 表示上游返回 403 Forbidden
type ForbiddenError struct {
	StatusCode int
	Body       string
}

func (e *ForbiddenError) Error() string {
	return fmt.Sprintf("fetchAvailableModels 失败 (HTTP %d): %s", e.StatusCode, e.Body)
}

// NewAPIRequestWithURL 使用指定的 base URL 创建 Antigravity API 请求（v1internal 端点）
func NewAPIRequestWithURL(ctx context.Context, baseURL, action, accessToken string, body []byte) (*http.Request, error) {
	// 构建 URL，流式请求添加 ?alt=sse 参数
	apiURL := fmt.Sprintf("%s/v1internal:%s", baseURL, action)
	isStream := action == "streamGenerateContent"
	if isStream {
		apiURL += "?alt=sse"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	setV1InternalHeaders(ctx, req, accessToken, isStream)

	return req, nil
}

// NewAPIRequest 使用默认 URL 创建 Antigravity API 请求（v1internal 端点）
// 向后兼容：仅使用默认 BaseURL
func NewAPIRequest(ctx context.Context, action, accessToken string, body []byte) (*http.Request, error) {
	return NewAPIRequestWithURL(ctx, BaseURL, action, accessToken, body)
}

// setV1InternalHeaders 设置 v1internal 请求的公共 Headers（与官方 Antigravity 客户端保持一致）。
// 除 Content-Type/Authorization/User-Agent 外，真实客户端还携带 X-Goog-Api-Client 与
// Client-Metadata；流式请求额外携带 Accept: text/event-stream。
func setV1InternalHeaders(ctx context.Context, req *http.Request, accessToken string, streaming bool) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("User-Agent", GetUserAgentForContext(ctx))
	req.Header.Set("X-Goog-Api-Client", GoogleCloudSDKAPIClient)
	req.Header.Set("Client-Metadata", ClientMetadataForContext(ctx))
	if streaming {
		req.Header.Set("Accept", "text/event-stream")
	}
}

// TokenResponse Google OAuth token 响应
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int64  `json:"expires_in"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

// UserInfo Google 用户信息
type UserInfo struct {
	Email      string `json:"email"`
	Name       string `json:"name,omitempty"`
	GivenName  string `json:"given_name,omitempty"`
	FamilyName string `json:"family_name,omitempty"`
	Picture    string `json:"picture,omitempty"`
}

// LoadCodeAssistRequest loadCodeAssist 请求
type LoadCodeAssistRequest struct {
	Metadata struct {
		IDEType    string `json:"ideType"`
		IDEVersion string `json:"ideVersion"`
		IDEName    string `json:"ideName"`
		Platform   string `json:"platform,omitempty"`
	} `json:"metadata"`
}

// TierInfo 账户类型信息
type TierInfo struct {
	ID          string `json:"id"`          // free-tier, g1-pro-tier, g1-ultra-tier
	Name        string `json:"name"`        // 显示名称
	Description string `json:"description"` // 描述
}

// UnmarshalJSON supports both legacy string tiers and object tiers.
func (t *TierInfo) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	if data[0] == '"' {
		var id string
		if err := json.Unmarshal(data, &id); err != nil {
			return err
		}
		t.ID = id
		return nil
	}
	type alias TierInfo
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*t = TierInfo(decoded)
	return nil
}

// IneligibleTier 不符合条件的层级信息
type IneligibleTier struct {
	Tier *TierInfo `json:"tier,omitempty"`
	// ReasonCode 不符合条件的原因代码，如 INELIGIBLE_ACCOUNT
	ReasonCode    string `json:"reasonCode,omitempty"`
	ReasonMessage string `json:"reasonMessage,omitempty"`
}

// LoadCodeAssistResponse loadCodeAssist 响应
type LoadCodeAssistResponse struct {
	CloudAICompanionProject string            `json:"cloudaicompanionProject"`
	CurrentTier             *TierInfo         `json:"currentTier,omitempty"`
	PaidTier                *PaidTierInfo     `json:"paidTier,omitempty"`
	IneligibleTiers         []*IneligibleTier `json:"ineligibleTiers,omitempty"`
}

// PaidTierInfo 付费等级信息，包含 AI Credits 余额。
type PaidTierInfo struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Description      string            `json:"description"`
	AvailableCredits []AvailableCredit `json:"availableCredits,omitempty"`
}

// UnmarshalJSON 兼容 paidTier 既可能是字符串也可能是对象的情况。
func (p *PaidTierInfo) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	if data[0] == '"' {
		var id string
		if err := json.Unmarshal(data, &id); err != nil {
			return err
		}
		p.ID = id
		return nil
	}
	type alias PaidTierInfo
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = PaidTierInfo(raw)
	return nil
}

// AvailableCredit 表示一条 AI Credits 余额记录。
type AvailableCredit struct {
	CreditType                  string `json:"creditType,omitempty"`
	CreditAmount                string `json:"creditAmount,omitempty"`
	MinimumCreditAmountForUsage string `json:"minimumCreditAmountForUsage,omitempty"`
}

// GetAmount 将 creditAmount 解析为浮点数。
func (c *AvailableCredit) GetAmount() float64 {
	if c.CreditAmount == "" {
		return 0
	}
	var value float64
	_, _ = fmt.Sscanf(c.CreditAmount, "%f", &value)
	return value
}

// GetMinimumAmount 将 minimumCreditAmountForUsage 解析为浮点数。
func (c *AvailableCredit) GetMinimumAmount() float64 {
	if c.MinimumCreditAmountForUsage == "" {
		return 0
	}
	var value float64
	_, _ = fmt.Sscanf(c.MinimumCreditAmountForUsage, "%f", &value)
	return value
}

// OnboardUserRequest onboardUser 请求
type OnboardUserRequest struct {
	TierID   string `json:"tierId"`
	Metadata struct {
		IDEType    string `json:"ideType"`
		Platform   string `json:"platform,omitempty"`
		PluginType string `json:"pluginType,omitempty"`
	} `json:"metadata"`
}

// OnboardUserResponse onboardUser 响应
type OnboardUserResponse struct {
	Name     string         `json:"name,omitempty"`
	Done     bool           `json:"done"`
	Response map[string]any `json:"response,omitempty"`
}

// GetTier 获取账户类型
// 优先返回 paidTier（付费订阅级别），否则返回 currentTier
func (r *LoadCodeAssistResponse) GetTier() string {
	if r.PaidTier != nil && r.PaidTier.ID != "" {
		return r.PaidTier.ID
	}
	if r.CurrentTier != nil {
		return r.CurrentTier.ID
	}
	return ""
}

// GetAvailableCredits 返回 paid tier 中的 AI Credits 余额列表。
func (r *LoadCodeAssistResponse) GetAvailableCredits() []AvailableCredit {
	if r.PaidTier == nil {
		return nil
	}
	return r.PaidTier.AvailableCredits
}

// TierIDToPlanType 将 tier ID 映射为用户可见的套餐名。
func TierIDToPlanType(tierID string) string {
	switch strings.ToLower(strings.TrimSpace(tierID)) {
	case "free-tier":
		return "Free"
	case "g1-pro-tier":
		return "Pro"
	case "g1-ultra-tier":
		return "Ultra"
	default:
		if tierID == "" {
			return "Free"
		}
		// Google 新增的细分档位（如 g1-ultra-lite-tier、g1-pro-plus-tier）仍归入 Ultra / Pro。
		if plan := paidPlanFromTierID(tierID); plan != "" {
			return plan
		}
		return tierID
	}
}

// paidPlanFromTierID 识别 g1-ultra-*-tier / g1-pro-*-tier 形式的付费档位 ID，未知时返回空串。
func paidPlanFromTierID(tierID string) string {
	id := strings.ToLower(strings.TrimSpace(tierID))
	if !strings.HasSuffix(id, "-tier") {
		return ""
	}
	switch {
	case strings.HasPrefix(id, "g1-ultra-"):
		return "Ultra"
	case strings.HasPrefix(id, "g1-pro-"):
		return "Pro"
	default:
		return ""
	}
}

// IsPaidPlanType 判断账号记录的 plan_type 是否为付费套餐，兼容旧记录里直接保存的档位 ID。
func IsPaidPlanType(planType string) bool {
	switch strings.ToLower(strings.TrimSpace(planType)) {
	case "pro", "ultra":
		return true
	}
	return paidPlanFromTierID(planType) != ""
}

// Client Antigravity API 客户端
type Client struct {
	httpClient *http.Client
}

// CloseIdleConnections 主动关闭客户端底层空闲连接（供未落库账号的临时校验/授权流程释放套接字）。
func (c *Client) CloseIdleConnections() {
	if c != nil && c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
}

const (
	// proxyDialTimeout 代理 TCP 连接超时（含代理握手），代理不通时快速失败
	proxyDialTimeout = 5 * time.Second
	// proxyTLSHandshakeTimeout 代理 TLS 握手超时
	proxyTLSHandshakeTimeout = 5 * time.Second
	// clientTimeout 整体请求超时（含连接、发送、等待响应、读取 body）
	clientTimeout = 10 * time.Second
	// clientDialKeepAlive TCP KeepAlive 探测间隔
	clientDialKeepAlive = 30 * time.Second
	// clientIdleConnTimeout 空闲长连接保留时长
	clientIdleConnTimeout = 90 * time.Second
	// clientMaxIdleConns 控制面连接池最大空闲连接数
	clientMaxIdleConns = 64
	// clientMaxIdleConnsPerHost 控制面单主机最大空闲连接数
	clientMaxIdleConnsPerHost = 16
	// clientHTTP2ReadIdleTimeout H2 连接空闲健康 PING 间隔
	clientHTTP2ReadIdleTimeout = 10 * time.Second
	// clientHTTP2PingTimeout H2 PING 应答超时
	clientHTTP2PingTimeout = 5 * time.Second
	// maxCachedClientTransports 控制面缓存池最大 Transport 条目数
	maxCachedClientTransports = 1024
	// cachedTransportIdleTTL 空闲 Transport 淘汰阈值
	cachedTransportIdleTTL = 15 * time.Minute
)

type cachedTransportEntry struct {
	rt       http.RoundTripper
	closer   func()
	lastUsed atomic.Int64
}

var (
	sharedTransportMu sync.RWMutex
	sharedTransports  = make(map[string]*cachedTransportEntry)
)

func getOrBuildSharedRoundTripper(cacheKey string, builder func() (http.RoundTripper, func(), error)) (http.RoundTripper, error) {
	now := time.Now()
	nowNano := now.UnixNano()

	sharedTransportMu.RLock()
	if entry, ok := sharedTransports[cacheKey]; ok {
		entry.lastUsed.Store(nowNano)
		sharedTransportMu.RUnlock()
		return entry.rt, nil
	}
	sharedTransportMu.RUnlock()

	sharedTransportMu.Lock()
	defer sharedTransportMu.Unlock()
	if entry, ok := sharedTransports[cacheKey]; ok {
		entry.lastUsed.Store(nowNano)
		return entry.rt, nil
	}

	// 淘汰超时空闲条目与超限最旧条目
	cutoff := now.Add(-cachedTransportIdleTTL).UnixNano()
	for k, e := range sharedTransports {
		if e.lastUsed.Load() <= cutoff {
			delete(sharedTransports, k)
			if e.closer != nil {
				e.closer()
			}
		}
	}
	for len(sharedTransports) >= maxCachedClientTransports {
		var (
			oldestKey  string
			oldestTime int64
			oldest     *cachedTransportEntry
		)
		for k, e := range sharedTransports {
			lu := e.lastUsed.Load()
			if oldest == nil || lu < oldestTime {
				oldestKey, oldestTime, oldest = k, lu, e
			}
		}
		if oldest == nil {
			break
		}
		delete(sharedTransports, oldestKey)
		if oldest.closer != nil {
			oldest.closer()
		}
	}

	rt, closer, err := builder()
	if err != nil {
		return nil, err
	}
	entry := &cachedTransportEntry{rt: rt, closer: closer}
	entry.lastUsed.Store(nowNano)
	sharedTransports[cacheKey] = entry
	return rt, nil
}

func buildPooledStandardTransport(parsedProxy *url.URL) (*http.Transport, error) {
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   proxyDialTimeout,
			KeepAlive: clientDialKeepAlive,
		}).DialContext,
		TLSHandshakeTimeout: proxyTLSHandshakeTimeout,
		MaxIdleConns:        clientMaxIdleConns,
		MaxIdleConnsPerHost: clientMaxIdleConnsPerHost,
		IdleConnTimeout:     clientIdleConnTimeout,
		// 与真实客户端一致，直连与走代理均协商 HTTP/2 并开启死连接主动 PING 探测。
		ForceAttemptHTTP2: true,
	}
	//nolint:staticcheck // Keep HTTP/2 keepalive PING configuration compatible with existing x/net upstream clients.
	if h2, err := http2.ConfigureTransports(transport); err == nil && h2 != nil {
		h2.ReadIdleTimeout = clientHTTP2ReadIdleTimeout
		h2.PingTimeout = clientHTTP2PingTimeout
	}
	if parsedProxy == nil {
		transport.Proxy = http.ProxyFromEnvironment
	} else {
		if err := proxyutil.ConfigureTransportProxy(transport, parsedProxy); err != nil {
			return nil, fmt.Errorf("configure proxy: %w", err)
		}
	}
	return transport, nil
}

type tlsAwareRoundTripper struct {
	tlsTransport http.RoundTripper
}

func (t *tlsAwareRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.tlsTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	httputil.DecompressResponseBody(resp)
	return resp, nil
}

func (t *tlsAwareRoundTripper) CloseIdleConnections() {
	if closer, ok := t.tlsTransport.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func buildTLSRoundTripper(parsedProxy *url.URL, tlsProfile *tlsfingerprint.Profile) (http.RoundTripper, func(), error) {
	dialOpts := tlsfingerprint.DialOptions{
		DialTimeout:         proxyDialTimeout,
		HandshakeTimeout:    proxyTLSHandshakeTimeout,
		KeepAlive:           clientDialKeepAlive,
		UseEnvironmentProxy: parsedProxy == nil,
	}
	if tlsfingerprint.ProfileSupportsHTTP2(tlsProfile) {
		h2RT, err := tlsfingerprint.NewHTTP2CapableTransport(tlsProfile, parsedProxy, dialOpts, tlsfingerprint.HTTP2TransportConfig{
			MaxIdleConns:          clientMaxIdleConns,
			MaxIdleConnsPerHost:   clientMaxIdleConnsPerHost,
			IdleConnTimeout:       clientIdleConnTimeout,
			ResponseHeaderTimeout: clientTimeout,
			ReadIdleTimeout:       clientHTTP2ReadIdleTimeout,
			PingTimeout:           clientHTTP2PingTimeout,
		})
		if err != nil {
			return nil, nil, err
		}
		wrapper := &tlsAwareRoundTripper{tlsTransport: h2RT}
		return wrapper, wrapper.CloseIdleConnections, nil
	}

	dialer, dErr := tlsfingerprint.NewProxyDialer(tlsProfile, parsedProxy, dialOpts)
	if dErr != nil {
		return nil, nil, dErr
	}
	tlsTr := &http.Transport{
		DialContext:           httpwire.WrapDialer(dialer.DialContext),
		DialTLSContext:        httpwire.WrapDialer(dialer.DialTLSContext),
		DisableCompression:    true,
		MaxIdleConns:          clientMaxIdleConns,
		MaxIdleConnsPerHost:   clientMaxIdleConnsPerHost,
		IdleConnTimeout:       clientIdleConnTimeout,
		ResponseHeaderTimeout: clientTimeout,
		ForceAttemptHTTP2:     false,
	}
	wrapper := &tlsAwareRoundTripper{tlsTransport: tlsTr}
	return wrapper, wrapper.CloseIdleConnections, nil
}

// NewClient 创建独立（不跨账号共享连接池）的 Antigravity API 客户端，适用于未落库账号的单次授权/校验流程。
func NewClient(proxyURL string) (*Client, error) {
	return NewClientWithTLS(proxyURL, nil)
}

// NewClientWithTLS 创建独立（不跨账号共享连接池）且可选携带 uTLS 指纹的 Antigravity API 客户端。
// 未指定 accountID 的临时客户端绝不放入全局缓存池，防止批量导入/授权时跨账号复用同一连接或 TLS Session Ticket。
func NewClientWithTLS(proxyURL string, tlsProfile *tlsfingerprint.Profile) (*Client, error) {
	return NewClientForAccount(proxyURL, 0, tlsProfile)
}

// NewClientForAccount 创建按账号级隔离复用连接池与 TLS Session Ticket 的控制面客户端：
//   - accountID > 0：按 (accountID, proxy, tlsProfile) 隔离缓存长连接池与 uTLS 会话票据，
//     同一账号的控制面调用复用连接消除重复握手，不同账号（含共享同一旋转代理网关）物理隔离绝不串连；
//   - accountID <= 0：创建一次性独立 Transport，不写入跨调用共享缓存池。
func NewClientForAccount(proxyURL string, accountID int64, tlsProfile *tlsfingerprint.Profile) (*Client, error) {
	normalizedProxy, parsed, err := proxyurl.Parse(proxyURL)
	if err != nil {
		return nil, err
	}
	proxyKey := "direct"
	if parsed != nil {
		proxyKey = normalizedProxy
	}

	if tlsProfile == nil {
		if accountID <= 0 {
			tr, trErr := buildPooledStandardTransport(parsed)
			if trErr != nil {
				return nil, trErr
			}
			return &Client{
				httpClient: &http.Client{
					Timeout:   clientTimeout,
					Transport: tr,
				},
			}, nil
		}
		cacheKey := "std|acct:" + strconv.FormatInt(accountID, 10) + "|" + proxyKey
		rt, buildErr := getOrBuildSharedRoundTripper(cacheKey, func() (http.RoundTripper, func(), error) {
			tr, trErr := buildPooledStandardTransport(parsed)
			if trErr != nil {
				return nil, nil, trErr
			}
			return tr, tr.CloseIdleConnections, nil
		})
		if buildErr != nil {
			return nil, buildErr
		}
		return &Client{
			httpClient: &http.Client{
				Timeout:   clientTimeout,
				Transport: rt,
			},
		}, nil
	}

	if err := tlsfingerprint.ValidateProfile(tlsProfile); err != nil {
		return nil, err
	}
	if accountID <= 0 {
		rt, _, buildErr := buildTLSRoundTripper(parsed, tlsProfile)
		if buildErr != nil {
			return nil, buildErr
		}
		return &Client{
			httpClient: &http.Client{
				Timeout:   clientTimeout,
				Transport: rt,
			},
		}, nil
	}
	cacheKey := "tls|acct:" + strconv.FormatInt(accountID, 10) + "|" + proxyKey + "|fp:" + tlsfingerprint.ProfileCacheKey(tlsProfile)
	rt, buildErr := getOrBuildSharedRoundTripper(cacheKey, func() (http.RoundTripper, func(), error) {
		return buildTLSRoundTripper(parsed, tlsProfile)
	})
	if buildErr != nil {
		return nil, buildErr
	}
	return &Client{
		httpClient: &http.Client{
			Timeout:   clientTimeout,
			Transport: rt,
		},
	}, nil
}

// IsConnectionError 判断是否为连接错误（网络超时、DNS 失败、连接拒绝）
func IsConnectionError(err error) bool {
	if err == nil {
		return false
	}

	// 检查超时错误
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}

	// 检查连接错误（DNS 失败、连接拒绝）
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}

	// 检查 URL 错误
	var urlErr *url.Error
	return errors.As(err, &urlErr)
}

// shouldFallbackToNextURL 判断是否应切换到下一个 URL
// 与 Antigravity-Manager 保持一致：连接错误、429、408、404、5xx 触发 URL 降级
func shouldFallbackToNextURL(err error, statusCode int) bool {
	if IsConnectionError(err) {
		return true
	}
	return statusCode == http.StatusTooManyRequests ||
		statusCode == http.StatusRequestTimeout ||
		statusCode == http.StatusNotFound ||
		statusCode >= 500
}

// ExchangeCode 用 authorization code 交换 token
func (c *Client) ExchangeCode(ctx context.Context, code, codeVerifier string) (*TokenResponse, error) {
	clientSecret, err := getClientSecret()
	if err != nil {
		return nil, err
	}

	params := url.Values{}
	params.Set("client_id", ClientID)
	params.Set("client_secret", clientSecret)
	params.Set("code", code)
	params.Set("redirect_uri", RedirectURI)
	params.Set("grant_type", "authorization_code")
	params.Set("code_verifier", codeVerifier)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, TokenURL, strings.NewReader(params.Encode()))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", GetUserAgentForContext(ctx))

	resp, err := servertiming.Do(c.httpClient, req)
	if err != nil {
		return nil, fmt.Errorf("token 交换请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token 交换失败 (HTTP %d): %s", resp.StatusCode, string(bodyBytes))
	}

	var tokenResp TokenResponse
	if err := json.Unmarshal(bodyBytes, &tokenResp); err != nil {
		return nil, fmt.Errorf("token 解析失败: %w", err)
	}

	return &tokenResp, nil
}

// RefreshToken 刷新 access_token
func (c *Client) RefreshToken(ctx context.Context, refreshToken string) (*TokenResponse, error) {
	clientSecret, err := getClientSecret()
	if err != nil {
		return nil, err
	}

	params := url.Values{}
	params.Set("client_id", ClientID)
	params.Set("client_secret", clientSecret)
	params.Set("refresh_token", refreshToken)
	params.Set("grant_type", "refresh_token")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, TokenURL, strings.NewReader(params.Encode()))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", GetUserAgentForContext(ctx))

	resp, err := servertiming.Do(c.httpClient, req)
	if err != nil {
		return nil, fmt.Errorf("token 刷新请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token 刷新失败 (HTTP %d): %s", resp.StatusCode, string(bodyBytes))
	}

	var tokenResp TokenResponse
	if err := json.Unmarshal(bodyBytes, &tokenResp); err != nil {
		return nil, fmt.Errorf("token 解析失败: %w", err)
	}

	return &tokenResp, nil
}

// GetUserInfo 获取用户信息
func (c *Client) GetUserInfo(ctx context.Context, accessToken string) (*UserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, UserInfoURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	// 真实客户端的每个请求都带 antigravity UA；Go 默认的 Go-http-client/1.1 是可指纹差异。
	req.Header.Set("User-Agent", GetUserAgentForContext(ctx))

	resp, err := servertiming.Do(c.httpClient, req)
	if err != nil {
		return nil, fmt.Errorf("用户信息请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取用户信息失败 (HTTP %d): %s", resp.StatusCode, string(bodyBytes))
	}

	var userInfo UserInfo
	if err := json.Unmarshal(bodyBytes, &userInfo); err != nil {
		return nil, fmt.Errorf("用户信息解析失败: %w", err)
	}

	return &userInfo, nil
}

// LoadCodeAssist 获取账户信息，返回解析后的结构体和原始 JSON
// 支持 URL fallback：sandbox → daily → prod
func (c *Client) LoadCodeAssist(ctx context.Context, accessToken string) (*LoadCodeAssistResponse, map[string]any, error) {
	reqBody := LoadCodeAssistRequest{}
	reqBody.Metadata.IDEType = "ANTIGRAVITY"
	reqBody.Metadata.IDEVersion = GetUserAgentVersionForContext(ctx)
	reqBody.Metadata.IDEName = "antigravity"
	reqBody.Metadata.Platform = EffectiveDevicePlatformForContext(ctx)

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, nil, fmt.Errorf("序列化请求失败: %w", err)
	}

	// 固定顺序：prod -> daily
	availableURLs := BaseURLs

	var lastErr error
	for urlIdx, baseURL := range availableURLs {
		apiURL := baseURL + "/v1internal:loadCodeAssist"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
		if err != nil {
			lastErr = fmt.Errorf("创建请求失败: %w", err)
			continue
		}
		setV1InternalHeaders(ctx, req, accessToken, false)

		resp, err := servertiming.Do(c.httpClient, req)
		if err != nil {
			lastErr = fmt.Errorf("loadCodeAssist 请求失败: %w", err)
			if shouldFallbackToNextURL(err, 0) && urlIdx < len(availableURLs)-1 {
				log.Printf("[antigravity] loadCodeAssist URL fallback: %s -> %s", baseURL, availableURLs[urlIdx+1])
				continue
			}
			return nil, nil, lastErr
		}

		respBodyBytes, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close() // 立即关闭，避免循环内 defer 导致的资源泄漏
		if err != nil {
			return nil, nil, fmt.Errorf("读取响应失败: %w", err)
		}

		// 检查是否需要 URL 降级
		if shouldFallbackToNextURL(nil, resp.StatusCode) && urlIdx < len(availableURLs)-1 {
			log.Printf("[antigravity] loadCodeAssist URL fallback (HTTP %d): %s -> %s", resp.StatusCode, baseURL, availableURLs[urlIdx+1])
			continue
		}

		if resp.StatusCode != http.StatusOK {
			return nil, nil, fmt.Errorf("loadCodeAssist 失败 (HTTP %d): %s", resp.StatusCode, string(respBodyBytes))
		}

		var loadResp LoadCodeAssistResponse
		if err := json.Unmarshal(respBodyBytes, &loadResp); err != nil {
			return nil, nil, fmt.Errorf("响应解析失败: %w", err)
		}

		// 解析原始 JSON 为 map
		var rawResp map[string]any
		_ = json.Unmarshal(respBodyBytes, &rawResp)

		// 标记成功的 URL，下次优先使用
		DefaultURLAvailability.MarkSuccess(baseURL)
		return &loadResp, rawResp, nil
	}

	return nil, nil, lastErr
}

// OnboardUser 触发账号 onboarding，并返回 project_id
// 说明：
// 1) 部分账号 loadCodeAssist 不会立即返回 cloudaicompanionProject；
// 2) 这时需要调用 onboardUser 完成初始化，之后才能拿到 project_id。
func (c *Client) OnboardUser(ctx context.Context, accessToken, tierID string) (string, error) {
	tierID = strings.TrimSpace(tierID)
	if tierID == "" {
		return "", fmt.Errorf("tier_id 为空")
	}

	reqBody := OnboardUserRequest{TierID: tierID}
	reqBody.Metadata.IDEType = "ANTIGRAVITY"
	reqBody.Metadata.Platform = EffectiveDevicePlatformForContext(ctx)
	reqBody.Metadata.PluginType = "GEMINI"

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("序列化请求失败: %w", err)
	}

	availableURLs := BaseURLs
	var lastErr error

	for urlIdx, baseURL := range availableURLs {
		apiURL := baseURL + "/v1internal:onboardUser"

		for attempt := 1; attempt <= 5; attempt++ {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
			if err != nil {
				lastErr = fmt.Errorf("创建请求失败: %w", err)
				break
			}
			setV1InternalHeaders(ctx, req, accessToken, false)

			resp, err := servertiming.Do(c.httpClient, req)
			if err != nil {
				lastErr = fmt.Errorf("onboardUser 请求失败: %w", err)
				if shouldFallbackToNextURL(err, 0) && urlIdx < len(availableURLs)-1 {
					log.Printf("[antigravity] onboardUser URL fallback: %s -> %s", baseURL, availableURLs[urlIdx+1])
					break
				}
				return "", lastErr
			}

			respBodyBytes, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil {
				return "", fmt.Errorf("读取响应失败: %w", err)
			}

			if shouldFallbackToNextURL(nil, resp.StatusCode) && urlIdx < len(availableURLs)-1 {
				log.Printf("[antigravity] onboardUser URL fallback (HTTP %d): %s -> %s", resp.StatusCode, baseURL, availableURLs[urlIdx+1])
				break
			}

			if resp.StatusCode != http.StatusOK {
				lastErr = fmt.Errorf("onboardUser 失败 (HTTP %d): %s", resp.StatusCode, string(respBodyBytes))
				return "", lastErr
			}

			var onboardResp OnboardUserResponse
			if err := json.Unmarshal(respBodyBytes, &onboardResp); err != nil {
				lastErr = fmt.Errorf("onboardUser 响应解析失败: %w", err)
				return "", lastErr
			}

			if onboardResp.Done {
				if projectID := extractProjectIDFromOnboardResponse(onboardResp.Response); projectID != "" {
					DefaultURLAvailability.MarkSuccess(baseURL)
					return projectID, nil
				}
				lastErr = fmt.Errorf("onboardUser 完成但未返回 project_id")
				return "", lastErr
			}

			// done=false 时等待后重试，避免在上游仍未完成时提前结束轮询。
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
	}

	if lastErr != nil {
		return "", lastErr
	}
	return "", fmt.Errorf("onboardUser 未返回 project_id")
}

func extractProjectIDFromOnboardResponse(resp map[string]any) string {
	if len(resp) == 0 {
		return ""
	}

	if v, ok := resp["cloudaicompanionProject"]; ok {
		switch project := v.(type) {
		case string:
			return strings.TrimSpace(project)
		case map[string]any:
			if id, ok := project["id"].(string); ok {
				return strings.TrimSpace(id)
			}
		}
	}

	return ""
}

// ModelQuotaInfo 模型配额信息
type ModelQuotaInfo struct {
	RemainingFraction float64 `json:"remainingFraction"`
	ResetTime         string  `json:"resetTime,omitempty"`
}

// ModelInfo 模型信息
type ModelInfo struct {
	QuotaInfo          *ModelQuotaInfo `json:"quotaInfo,omitempty"`
	DisplayName        string          `json:"displayName,omitempty"`
	SupportsImages     *bool           `json:"supportsImages,omitempty"`
	SupportsThinking   *bool           `json:"supportsThinking,omitempty"`
	ThinkingBudget     *int            `json:"thinkingBudget,omitempty"`
	Recommended        *bool           `json:"recommended,omitempty"`
	MaxTokens          *int            `json:"maxTokens,omitempty"`
	MaxOutputTokens    *int            `json:"maxOutputTokens,omitempty"`
	SupportedMimeTypes map[string]bool `json:"supportedMimeTypes,omitempty"`
}

// DeprecatedModelInfo 废弃模型转发信息
type DeprecatedModelInfo struct {
	NewModelID string `json:"newModelId"`
}

// FetchAvailableModelsRequest fetchAvailableModels 请求
type FetchAvailableModelsRequest struct {
	Project string `json:"project"`
}

// FetchAvailableModelsResponse fetchAvailableModels 响应
type FetchAvailableModelsResponse struct {
	Models             map[string]ModelInfo           `json:"models"`
	DeprecatedModelIDs map[string]DeprecatedModelInfo `json:"deprecatedModelIds,omitempty"`
}

// FetchAvailableModels 获取可用模型和配额信息，返回解析后的结构体和原始 JSON
// 固定顺序：prod -> daily
func (c *Client) FetchAvailableModels(ctx context.Context, accessToken, projectID string, bodyLimit int64) (*FetchAvailableModelsResponse, map[string]any, error) {
	return c.FetchAvailableModelsWithURLs(ctx, accessToken, projectID, bodyLimit, BaseURLs, false)
}

// FetchAvailableModelsFromURL 获取指定端点的模型目录，不回退到其他端点。
// 模型发现应使用与生成请求相同的端点，避免返回该端点无法访问的模型。
func (c *Client) FetchAvailableModelsFromURL(ctx context.Context, baseURL, accessToken, projectID string, bodyLimit int64) (*FetchAvailableModelsResponse, map[string]any, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil, nil, errors.New("fetchAvailableModels base URL is required")
	}
	return c.fetchAvailableModels(ctx, accessToken, projectID, bodyLimit, []string{baseURL}, false, true)
}

// FetchAvailableModelsWithURLs 按指定顺序获取可用模型和配额信息，支持在 401/403 或空模型列表时降级到后续端点。
func (c *Client) FetchAvailableModelsWithURLs(
	ctx context.Context,
	accessToken, projectID string,
	bodyLimit int64,
	baseURLs []string,
	fallbackOnAuthError bool,
) (*FetchAvailableModelsResponse, map[string]any, error) {
	return c.fetchAvailableModels(ctx, accessToken, projectID, bodyLimit, baseURLs, fallbackOnAuthError, false)
}

// fetchAvailableModels 是模型目录查询的公共实现。fixedEndpoint=true 时只访问给定端点，
// 且不跟随重定向，避免拿到另一个端点的模型目录。
func (c *Client) fetchAvailableModels(
	ctx context.Context,
	accessToken, projectID string,
	bodyLimit int64,
	baseURLs []string,
	fallbackOnAuthError bool,
	fixedEndpoint bool,
) (*FetchAvailableModelsResponse, map[string]any, error) {
	if c == nil || c.httpClient == nil {
		return nil, nil, errors.New("antigravity client is not configured")
	}
	if bodyLimit <= 0 {
		return nil, nil, errors.New("fetchAvailableModels body limit must be positive")
	}

	availableURLs := baseURLs
	if len(availableURLs) == 0 {
		availableURLs = BaseURLs
	}
	if len(availableURLs) == 0 {
		return nil, nil, errors.New("no antigravity base URLs configured")
	}

	reqBody := FetchAvailableModelsRequest{Project: projectID}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, nil, fmt.Errorf("序列化请求失败: %w", err)
	}

	fetchClient := c.fetchAvailableModelsHTTPClient()
	if fixedEndpoint {
		fetchClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	var (
		lastErr      error
		emptyResp    *FetchAvailableModelsResponse
		emptyRaw     map[string]any
		hasEmptyResp bool
	)
	for urlIdx, baseURL := range availableURLs {
		apiURL := baseURL + "/v1internal:fetchAvailableModels"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
		if err != nil {
			lastErr = fmt.Errorf("创建请求失败: %w", err)
			continue
		}
		setV1InternalHeaders(ctx, req, accessToken, false)

		resp, err := servertiming.Do(fetchClient, req)
		if err != nil {
			lastErr = fmt.Errorf("fetchAvailableModels 请求失败: %w", err)
			if shouldFallbackToNextURL(err, 0) && urlIdx < len(availableURLs)-1 {
				log.Printf("[antigravity] fetchAvailableModels URL fallback: %s -> %s", baseURL, availableURLs[urlIdx+1])
				continue
			}
			if hasEmptyResp {
				return emptyResp, emptyRaw, nil
			}
			return nil, nil, lastErr
		}

		respBodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, bodyLimit+1))
		_ = resp.Body.Close() // 立即关闭，避免循环内 defer 导致的资源泄漏
		if err != nil {
			return nil, nil, fmt.Errorf("读取响应失败: %w", err)
		}
		if int64(len(respBodyBytes)) > bodyLimit {
			return nil, nil, fmt.Errorf("响应超过 %d 字节", bodyLimit)
		}

		// 检查是否需要 URL 降级
		isAuthErr := resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden
		if (shouldFallbackToNextURL(nil, resp.StatusCode) || (fallbackOnAuthError && isAuthErr)) && urlIdx < len(availableURLs)-1 {
			if resp.StatusCode == http.StatusForbidden {
				lastErr = &ForbiddenError{
					StatusCode: resp.StatusCode,
					Body:       string(respBodyBytes),
				}
			} else {
				lastErr = fmt.Errorf("fetchAvailableModels 失败 (HTTP %d): %s", resp.StatusCode, string(respBodyBytes))
			}
			log.Printf("[antigravity] fetchAvailableModels URL fallback (HTTP %d): %s -> %s", resp.StatusCode, baseURL, availableURLs[urlIdx+1])
			continue
		}

		if resp.StatusCode == http.StatusForbidden {
			return nil, nil, &ForbiddenError{
				StatusCode: resp.StatusCode,
				Body:       string(respBodyBytes),
			}
		}

		if resp.StatusCode != http.StatusOK {
			if hasEmptyResp {
				return emptyResp, emptyRaw, nil
			}
			return nil, nil, fmt.Errorf("fetchAvailableModels 失败 (HTTP %d): %s", resp.StatusCode, string(respBodyBytes))
		}

		var modelsResp FetchAvailableModelsResponse
		if err := json.Unmarshal(respBodyBytes, &modelsResp); err != nil {
			if hasEmptyResp {
				return emptyResp, emptyRaw, nil
			}
			return nil, nil, fmt.Errorf("响应解析失败: %w", err)
		}

		// 解析原始 JSON 为 map
		var rawResp map[string]any
		_ = json.Unmarshal(respBodyBytes, &rawResp)

		if len(modelsResp.Models) == 0 && urlIdx < len(availableURLs)-1 {
			emptyResp = &modelsResp
			emptyRaw = rawResp
			hasEmptyResp = true
			log.Printf("[antigravity] fetchAvailableModels empty models fallback: %s -> %s", baseURL, availableURLs[urlIdx+1])
			continue
		}

		// 标记成功的 URL，下次优先使用
		DefaultURLAvailability.MarkSuccess(baseURL)
		return &modelsResp, rawResp, nil
	}

	if hasEmptyResp {
		return emptyResp, emptyRaw, nil
	}
	return nil, nil, lastErr
}

// QuotaSummaryBucket 是 retrieveUserQuotaSummary 的单个配额桶。
// remainingFraction 用指针区分“上游没给”和“剩余为 0”。
type QuotaSummaryBucket struct {
	BucketID          string   `json:"bucketId,omitempty"`
	DisplayName       string   `json:"displayName,omitempty"`
	Description       string   `json:"description,omitempty"`
	Window            string   `json:"window,omitempty"`
	RemainingFraction *float64 `json:"remainingFraction,omitempty"`
	RemainingAmount   *float64 `json:"remainingAmount,omitempty"`
	Disabled          bool     `json:"disabled,omitempty"`
	ResetTime         string   `json:"resetTime,omitempty"`
	Models            []string `json:"models,omitempty"`
}

// QuotaSummaryGroup 是 retrieveUserQuotaSummary 的配额分组。
type QuotaSummaryGroup struct {
	DisplayName string               `json:"displayName,omitempty"`
	Description string               `json:"description,omitempty"`
	Buckets     []QuotaSummaryBucket `json:"buckets,omitempty"`
}

// RetrieveUserQuotaSummaryResponse 是 v1internal:retrieveUserQuotaSummary 的响应。
type RetrieveUserQuotaSummaryResponse struct {
	Buckets     []QuotaSummaryBucket `json:"buckets,omitempty"`
	Groups      []QuotaSummaryGroup  `json:"groups,omitempty"`
	Description string               `json:"description,omitempty"`
}

// RetrieveUserQuotaSummary 拉取账号级配额分组。
// 非 200（含 403）是普通错误，调用方据此回落到 fetchAvailableModels，不把它当成账号封禁。
func (c *Client) RetrieveUserQuotaSummary(ctx context.Context, accessToken, projectID string, bodyLimit int64) (*RetrieveUserQuotaSummaryResponse, error) {
	if c == nil || c.httpClient == nil {
		return nil, errors.New("antigravity client is not configured")
	}
	if bodyLimit <= 0 {
		return nil, errors.New("retrieveUserQuotaSummary body limit must be positive")
	}

	bodyBytes, err := json.Marshal(FetchAvailableModelsRequest{Project: projectID})
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %w", err)
	}

	availableURLs := BaseURLs
	fetchClient := c.fetchAvailableModelsHTTPClient()
	var lastErr error
	for urlIdx, baseURL := range availableURLs {
		apiURL := baseURL + "/v1internal:retrieveUserQuotaSummary"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
		if err != nil {
			lastErr = fmt.Errorf("创建请求失败: %w", err)
			continue
		}
		setV1InternalHeaders(ctx, req, accessToken, false)

		resp, err := servertiming.Do(fetchClient, req)
		if err != nil {
			lastErr = fmt.Errorf("retrieveUserQuotaSummary 请求失败: %w", err)
			if shouldFallbackToNextURL(err, 0) && urlIdx < len(availableURLs)-1 {
				log.Printf("[antigravity] retrieveUserQuotaSummary URL fallback: %s -> %s", baseURL, availableURLs[urlIdx+1])
				continue
			}
			return nil, lastErr
		}

		respBodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, bodyLimit+1))
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("读取响应失败: %w", err)
		}
		if int64(len(respBodyBytes)) > bodyLimit {
			return nil, fmt.Errorf("响应超过 %d 字节", bodyLimit)
		}

		if shouldFallbackToNextURL(nil, resp.StatusCode) && urlIdx < len(availableURLs)-1 {
			log.Printf("[antigravity] retrieveUserQuotaSummary URL fallback (HTTP %d): %s -> %s", resp.StatusCode, baseURL, availableURLs[urlIdx+1])
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("retrieveUserQuotaSummary 失败 (HTTP %d): %s", resp.StatusCode, string(respBodyBytes))
		}

		var summary RetrieveUserQuotaSummaryResponse
		if err := json.Unmarshal(respBodyBytes, &summary); err != nil {
			return nil, fmt.Errorf("响应解析失败: %w", err)
		}
		DefaultURLAvailability.MarkSuccess(baseURL)
		return &summary, nil
	}

	return nil, lastErr
}

func (c *Client) fetchAvailableModelsHTTPClient() *http.Client {
	fetchClient := *c.httpClient
	fetchClient.CheckRedirect = checkFetchAvailableModelsRedirect
	return &fetchClient
}

func checkFetchAvailableModelsRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if req == nil || req.URL == nil {
		return errors.New("redirect url is nil")
	}
	if !isAllowedFetchAvailableModelsRedirectHost(req.URL.Hostname()) {
		return fmt.Errorf("redirect to unsupported host: %s", req.URL.Hostname())
	}
	return nil
}

func isAllowedFetchAvailableModelsRedirectHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	for _, baseURL := range BaseURLs {
		parsed, err := url.Parse(baseURL)
		if err != nil {
			continue
		}
		if strings.EqualFold(host, parsed.Hostname()) {
			return true
		}
	}
	return false
}

// ── Privacy API ──────────────────────────────────────────────────────

// privacyBaseURL 隐私设置 API 仅使用 daily 端点（与 Antigravity 客户端行为一致）
const privacyBaseURL = antigravityDailyBaseURL

// SetUserSettingsRequest setUserSettings 请求体
type SetUserSettingsRequest struct {
	UserSettings map[string]any `json:"user_settings"`
}

// FetchUserInfoRequest fetchUserInfo 请求体
type FetchUserInfoRequest struct {
	Project string `json:"project"`
}

// FetchUserInfoResponse fetchUserInfo 响应体
type FetchUserInfoResponse struct {
	UserSettings map[string]any `json:"userSettings,omitempty"`
	RegionCode   string         `json:"regionCode,omitempty"`
}

// IsPrivate 判断隐私是否已设置：userSettings 为空或不含 telemetryEnabled 表示已设置
func (r *FetchUserInfoResponse) IsPrivate() bool {
	if r == nil || r.UserSettings == nil {
		return true
	}
	_, hasTelemetry := r.UserSettings["telemetryEnabled"]
	return !hasTelemetry
}

// SetUserSettingsResponse setUserSettings 响应体
type SetUserSettingsResponse struct {
	UserSettings map[string]any `json:"userSettings,omitempty"`
}

// IsSuccess 判断 setUserSettings 是否成功：返回 {"userSettings":{}} 且无 telemetryEnabled
func (r *SetUserSettingsResponse) IsSuccess() bool {
	if r == nil {
		return false
	}
	// userSettings 为 nil 或空 map 均视为成功
	if len(r.UserSettings) == 0 {
		return true
	}
	// 如果包含 telemetryEnabled 字段，说明未成功清除
	_, hasTelemetry := r.UserSettings["telemetryEnabled"]
	return !hasTelemetry
}

// SetUserSettings 调用 setUserSettings API 设置用户隐私，返回解析后的响应
func (c *Client) SetUserSettings(ctx context.Context, accessToken string) (*SetUserSettingsResponse, error) {
	// 发送空 user_settings 以清除隐私设置
	payload := SetUserSettingsRequest{UserSettings: map[string]any{}}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %w", err)
	}

	apiURL := privacyBaseURL + "/v1internal:setUserSettings"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", GetUserAgentForContext(ctx))
	req.Header.Set("X-Goog-Api-Client", "gl-node/22.21.1")
	req.Host = "daily-cloudcode-pa.googleapis.com"

	resp, err := servertiming.Do(c.httpClient, req)
	if err != nil {
		return nil, fmt.Errorf("setUserSettings 请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("setUserSettings 失败 (HTTP %d): %s", resp.StatusCode, string(respBody))
	}

	var result SetUserSettingsResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("响应解析失败: %w", err)
	}

	return &result, nil
}

// FetchUserInfo 调用 fetchUserInfo API 获取用户隐私设置状态
func (c *Client) FetchUserInfo(ctx context.Context, accessToken, projectID string) (*FetchUserInfoResponse, error) {
	reqBody := FetchUserInfoRequest{Project: projectID}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %w", err)
	}

	apiURL := privacyBaseURL + "/v1internal:fetchUserInfo"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", GetUserAgentForContext(ctx))
	req.Header.Set("X-Goog-Api-Client", "gl-node/22.21.1")
	req.Host = "daily-cloudcode-pa.googleapis.com"

	resp, err := servertiming.Do(c.httpClient, req)
	if err != nil {
		return nil, fmt.Errorf("fetchUserInfo 请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetchUserInfo 失败 (HTTP %d): %s", resp.StatusCode, string(respBody))
	}

	var result FetchUserInfoResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("响应解析失败: %w", err)
	}

	return &result, nil
}
