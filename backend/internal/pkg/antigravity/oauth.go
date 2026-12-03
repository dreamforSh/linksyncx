package antigravity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	// Google OAuth 端点
	AuthorizeURL = "https://accounts.google.com/o/oauth2/v2/auth"
	TokenURL     = "https://oauth2.googleapis.com/token"
	UserInfoURL  = "https://www.googleapis.com/oauth2/v2/userinfo"

	// Antigravity OAuth 客户端凭证
	ClientID = "1071006060591-tmhssin2h21lcre235vtolojh4g403ep.apps.googleusercontent.com"

	// AntigravityOAuthClientSecretEnv 是 Antigravity OAuth client_secret 的环境变量名。
	AntigravityOAuthClientSecretEnv = "ANTIGRAVITY_OAUTH_CLIENT_SECRET"

	// AntigravityUserAgentVersionEnv 是 Antigravity User-Agent 版本号的环境变量名。
	AntigravityUserAgentVersionEnv = "ANTIGRAVITY_USER_AGENT_VERSION"

	// AntigravityUserAgentCLEnv 是 User-Agent 里 cl=<构建号> 的覆盖环境变量（升级到未收录版本时一起设置）。
	AntigravityUserAgentCLEnv = "ANTIGRAVITY_USER_AGENT_CL"

	// DefaultUserAgentVersion 是未通过环境变量或后台设置覆盖时使用的默认版本号。
	DefaultUserAgentVersion = "2.37.0"

	// 固定的 redirect_uri（用户需手动复制 code）
	RedirectURI = "http://localhost:8085/callback"

	// OAuth scopes
	Scopes = "https://www.googleapis.com/auth/cloud-platform " +
		"https://www.googleapis.com/auth/userinfo.email " +
		"https://www.googleapis.com/auth/userinfo.profile " +
		"https://www.googleapis.com/auth/cclog " +
		"https://www.googleapis.com/auth/experimentsandconfigs"

	// Session 过期时间
	SessionTTL = 30 * time.Minute

	// URL 可用性 TTL（不可用 URL 的恢复时间）
	URLAvailabilityTTL = 5 * time.Minute

	// Antigravity API 端点
	antigravityProdBaseURL  = "https://cloudcode-pa.googleapis.com"
	antigravityDailyBaseURL = "https://daily-cloudcode-pa.googleapis.com"
)

var userAgentVersionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

var buildChangelistPattern = regexp.MustCompile(`^\d{6,12}$`)

// defaultBuildChangelist 来自 ANTIGRAVITY_USER_AGENT_CL；为空时按版本表选择。
var defaultBuildChangelist string

// UserAgentVersionResolver 提供运行时 User-Agent 版本号覆盖能力。
type UserAgentVersionResolver func(ctx context.Context) string

var (
	// defaultUserAgentVersion 可通过环境变量 ANTIGRAVITY_USER_AGENT_VERSION 配置。
	defaultUserAgentVersion  = DefaultUserAgentVersion
	userAgentVersionMu       sync.RWMutex
	userAgentVersionResolver UserAgentVersionResolver
)

// defaultClientSecret 可通过环境变量 ANTIGRAVITY_OAUTH_CLIENT_SECRET 配置
var defaultClientSecret = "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"

func init() {
	// 从环境变量读取版本号，未设置则使用默认值
	if version := NormalizeUserAgentVersion(os.Getenv(AntigravityUserAgentVersionEnv)); version != "" {
		defaultUserAgentVersion = version
	}
	if cl := strings.TrimSpace(os.Getenv(AntigravityUserAgentCLEnv)); buildChangelistPattern.MatchString(cl) {
		defaultBuildChangelist = cl
	}
	// 从环境变量读取 client_secret，未设置则使用默认值
	if secret := os.Getenv(AntigravityOAuthClientSecretEnv); secret != "" {
		defaultClientSecret = secret
	}
}

// NormalizeUserAgentVersion 校验并归一化 Antigravity User-Agent 版本号。
func NormalizeUserAgentVersion(version string) string {
	version = strings.TrimSpace(version)
	if version == "" || !userAgentVersionPattern.MatchString(version) {
		return ""
	}
	return version
}

// GetDefaultUserAgentVersion 返回配置文件/环境变量层面的默认版本号。
func GetDefaultUserAgentVersion() string {
	return defaultUserAgentVersion
}

// SetUserAgentVersionResolver 设置运行时版本号解析器，通常由后台 settings 注入。
func SetUserAgentVersionResolver(resolver UserAgentVersionResolver) {
	userAgentVersionMu.Lock()
	defer userAgentVersionMu.Unlock()
	userAgentVersionResolver = resolver
}

// GetUserAgentVersionForContext 返回当前请求应使用的 Antigravity 版本号。
func GetUserAgentVersionForContext(ctx context.Context) string {
	if ctx == nil {
		ctx = context.Background()
	}
	userAgentVersionMu.RLock()
	resolver := userAgentVersionResolver
	userAgentVersionMu.RUnlock()
	if resolver != nil {
		if version := NormalizeUserAgentVersion(resolver(ctx)); version != "" {
			return version
		}
	}
	return defaultUserAgentVersion
}

// BuildUserAgent 使用指定版本号构造默认设备（windows/amd64）的 User-Agent；
// 版本为空或非法时回退默认值。账号级设备画像走 GetUserAgentForContext。
func BuildUserAgent(version string) string {
	return formatAntigravityUserAgent(version, "windows", "amd64")
}

// GetUserAgentForContext 返回当前请求应使用的 User-Agent：按客户端形态（默认 CLI）与账号设备构造。
// App 形态的版本号取后台设置 antigravity_user_agent_version / 环境变量；CLI 形态取 agy 版本。
func GetUserAgentForContext(ctx context.Context) string {
	goos, goarch := "windows", "amd64"
	if id, ok := deviceIdentityFromContext(ctx); ok {
		goos, goarch = id.goos, id.goarch
	}
	if ClientProfileFromContext(ctx) == ClientProfileApp {
		return formatAntigravityUserAgent(GetUserAgentVersionForContext(ctx), goos, goarch)
	}
	return cliUserAgent(goos, goarch)
}

// formatAntigravityUserAgent 构造官方 Hub 客户端（language server）的 User-Agent。
// 2.37.0 实抓（--subclient_type hub --override_user_agent_name antigravity）：
//
//	antigravity/hub/2.37.0 (aidev_client; os_type=windows; arch=amd64; cl=1033035865)
//
// os_type / arch 取 GOOS / GOARCH，cl 是该版本 language server 的构建 changelist。
func formatAntigravityUserAgent(version, goos, goarch string) string {
	key := userAgentMemoKey{version: version, goos: goos, goarch: goarch, fallback: defaultUserAgentVersion, cl: defaultBuildChangelist}
	if cached, ok := userAgentMemo.Load(key); ok {
		if ua, ok := cached.(string); ok {
			return ua
		}
	}
	if goos == "" || goarch == "" {
		goos, goarch = "windows", "amd64"
	}
	normalized := NormalizeUserAgentVersion(version)
	if normalized == "" {
		normalized = defaultUserAgentVersion
	}
	ua := fmt.Sprintf("antigravity/hub/%s (aidev_client; os_type=%s; arch=%s; cl=%s)", normalized, goos, goarch, buildChangelistForVersion(normalized))
	// 组合只有「版本 × 5 种设备」；每个上游请求都会构造 UA，缓存掉两次正则与 Sprintf。数量设上限防止异常输入撑大。
	if userAgentMemoSize.Load() < userAgentMemoLimit {
		if _, loaded := userAgentMemo.LoadOrStore(key, ua); !loaded {
			userAgentMemoSize.Add(1)
		}
	}
	return ua
}

type userAgentMemoKey struct {
	version, goos, goarch, fallback, cl string
}

const userAgentMemoLimit = 256

var (
	userAgentMemo     sync.Map // userAgentMemoKey -> string
	userAgentMemoSize atomic.Int64
)

// knownBuildChangelists 是已实抓版本的 language server 构建号（language_server.exe -stamp 的 "Built at CL"）。
var knownBuildChangelists = map[string]string{
	"2.37.0": "1033035865",
}

// buildChangelistForVersion 返回版本对应的构建号；未收录的版本沿用默认版本的构建号
// （可用环境变量 ANTIGRAVITY_USER_AGENT_CL 显式指定，与新版本号一起覆盖）。
func buildChangelistForVersion(version string) string {
	if cl, ok := knownBuildChangelists[version]; ok {
		return cl
	}
	if defaultBuildChangelist != "" {
		return defaultBuildChangelist
	}
	return knownBuildChangelists[DefaultUserAgentVersion]
}

// antigravityDevice 是一份已校验的官方客户端设备：UA 的 GOOS/GOARCH 与
// ClientMetadata.platform 枚举必须成对，不能混用。
type antigravityDevice struct {
	goos     string
	goarch   string
	platform string
}

type antigravityDeviceKey struct{}

// WithDeviceIdentity 把账号钉住的设备放进出站 context。
// 取值不在官方平台枚举内时忽略，调用方继续用默认 windows/amd64。
func WithDeviceIdentity(ctx context.Context, goos, goarch, platform string) context.Context {
	id, ok := normalizeAntigravityDevice(goos, goarch, platform)
	if !ok {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, antigravityDeviceKey{}, id)
}

// DevicePlatformFromContext 返回 loadCodeAssist / onboardUser 应上报的 platform 枚举。
// 未钉设备时返回空串，调用方保持原有的缺省行为。
func DevicePlatformFromContext(ctx context.Context) string {
	id, ok := deviceIdentityFromContext(ctx)
	if !ok {
		return ""
	}
	return id.platform
}

// EffectiveDevicePlatformForContext 返回与当前请求 User-Agent / Client-Metadata 严格自洽的平台枚举。
// 钉住设备时返回该设备的官方枚举（如 DARWIN_ARM64 / LINUX_AMD64）；未钉设备时返回 WINDOWS_AMD64，
// 与默认 UA（windows/amd64）及 Client-Metadata（WINDOWS）保持三端同源一致。
func EffectiveDevicePlatformForContext(ctx context.Context) string {
	if platform := DevicePlatformFromContext(ctx); platform != "" {
		return platform
	}
	return "WINDOWS_AMD64"
}

func deviceIdentityFromContext(ctx context.Context) (antigravityDevice, bool) {
	if ctx == nil {
		return antigravityDevice{}, false
	}
	id, ok := ctx.Value(antigravityDeviceKey{}).(antigravityDevice)
	return id, ok && id.goos != "" && id.goarch != ""
}

func normalizeAntigravityDevice(goos, goarch, platform string) (antigravityDevice, bool) {
	goos = strings.ToLower(strings.TrimSpace(goos))
	goarch = strings.ToLower(strings.TrimSpace(goarch))
	platform = strings.ToUpper(strings.TrimSpace(platform))
	var canonical antigravityDevice
	switch goos + "/" + goarch {
	case "darwin/arm64":
		canonical = antigravityDevice{"darwin", "arm64", "DARWIN_ARM64"}
	case "darwin/amd64":
		canonical = antigravityDevice{"darwin", "amd64", "DARWIN_AMD64"}
	case "linux/arm64":
		canonical = antigravityDevice{"linux", "arm64", "LINUX_ARM64"}
	case "linux/amd64":
		canonical = antigravityDevice{"linux", "amd64", "LINUX_AMD64"}
	case "windows/amd64":
		canonical = antigravityDevice{"windows", "amd64", "WINDOWS_AMD64"}
	default:
		return antigravityDevice{}, false
	}
	if platform != "" && platform != canonical.platform {
		return antigravityDevice{}, false
	}
	return canonical, true
}

// GetUserAgent 返回当前配置的 User-Agent。
func GetUserAgent() string {
	return GetUserAgentForContext(context.Background())
}

func getClientSecret() (string, error) {
	if v := strings.TrimSpace(defaultClientSecret); v != "" {
		return v, nil
	}
	return "", infraerrors.Newf(http.StatusBadRequest, "ANTIGRAVITY_OAUTH_CLIENT_SECRET_MISSING", "missing antigravity oauth client_secret; set %s", AntigravityOAuthClientSecretEnv)
}

// BaseURLs 定义 Antigravity API 端点（与 Antigravity-Manager 保持一致）
var BaseURLs = []string{
	antigravityProdBaseURL,  // prod (优先)
	antigravityDailyBaseURL, // daily sandbox (备用)
}

// BaseURL 默认 URL（保持向后兼容）
var BaseURL = BaseURLs[0]

// ForwardBaseURLs 返回 API 转发用的 URL 顺序（daily 优先）
func ForwardBaseURLs() []string {
	if len(BaseURLs) == 0 {
		return nil
	}
	urls := append([]string(nil), BaseURLs...)
	dailyIndex := -1
	for i, url := range urls {
		if url == antigravityDailyBaseURL {
			dailyIndex = i
			break
		}
	}
	if dailyIndex <= 0 {
		return urls
	}
	reordered := make([]string, 0, len(urls))
	reordered = append(reordered, urls[dailyIndex])
	for i, url := range urls {
		if i == dailyIndex {
			continue
		}
		reordered = append(reordered, url)
	}
	return reordered
}

// URLAvailability 管理 URL 可用性状态（带 TTL 自动恢复和动态优先级）
type URLAvailability struct {
	mu          sync.RWMutex
	unavailable map[string]time.Time // URL -> 恢复时间
	ttl         time.Duration
	lastSuccess string // 最近成功请求的 URL，优先使用
}

// DefaultURLAvailability 全局 URL 可用性管理器
var DefaultURLAvailability = NewURLAvailability(URLAvailabilityTTL)

// NewURLAvailability 创建 URL 可用性管理器
func NewURLAvailability(ttl time.Duration) *URLAvailability {
	return &URLAvailability{
		unavailable: make(map[string]time.Time),
		ttl:         ttl,
	}
}

// MarkUnavailable 标记 URL 临时不可用
func (u *URLAvailability) MarkUnavailable(url string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.unavailable[url] = time.Now().Add(u.ttl)
}

// MarkSuccess 标记 URL 请求成功，将其设为优先使用
func (u *URLAvailability) MarkSuccess(url string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.lastSuccess = url
	// 成功后清除该 URL 的不可用标记
	delete(u.unavailable, url)
}

// IsAvailable 检查 URL 是否可用
func (u *URLAvailability) IsAvailable(url string) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	expiry, exists := u.unavailable[url]
	if !exists {
		return true
	}
	return time.Now().After(expiry)
}

// GetAvailableURLs 返回可用的 URL 列表
// 最近成功的 URL 优先，其他按默认顺序
func (u *URLAvailability) GetAvailableURLs() []string {
	return u.GetAvailableURLsWithBase(BaseURLs)
}

// GetAvailableURLsWithBase 返回可用的 URL 列表（使用自定义顺序）
// 最近成功的 URL 优先，其他按传入顺序
func (u *URLAvailability) GetAvailableURLsWithBase(baseURLs []string) []string {
	u.mu.RLock()
	defer u.mu.RUnlock()

	now := time.Now()
	result := make([]string, 0, len(baseURLs))

	// 如果有最近成功的 URL 且可用，放在最前面
	if u.lastSuccess != "" {
		found := false
		for _, url := range baseURLs {
			if url == u.lastSuccess {
				found = true
				break
			}
		}
		if found {
			expiry, exists := u.unavailable[u.lastSuccess]
			if !exists || now.After(expiry) {
				result = append(result, u.lastSuccess)
			}
		}
	}

	// 添加其他可用的 URL（按传入顺序）
	for _, url := range baseURLs {
		// 跳过已添加的 lastSuccess
		if url == u.lastSuccess {
			continue
		}
		expiry, exists := u.unavailable[url]
		if !exists || now.After(expiry) {
			result = append(result, url)
		}
	}
	return result
}

// OAuthSession 保存 OAuth 授权流程的临时状态
type OAuthSession struct {
	State        string    `json:"state"`
	CodeVerifier string    `json:"code_verifier"`
	ProxyURL     string    `json:"proxy_url,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// SessionStore OAuth session 存储
type SessionStore struct {
	mu       sync.RWMutex
	sessions map[string]*OAuthSession
	stopCh   chan struct{}
}

func NewSessionStore() *SessionStore {
	store := &SessionStore{
		sessions: make(map[string]*OAuthSession),
		stopCh:   make(chan struct{}),
	}
	go store.cleanup()
	return store
}

func (s *SessionStore) Set(sessionID string, session *OAuthSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[sessionID] = session
}

func (s *SessionStore) Get(sessionID string) (*OAuthSession, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	session, ok := s.sessions[sessionID]
	if !ok {
		return nil, false
	}
	if time.Since(session.CreatedAt) > SessionTTL {
		return nil, false
	}
	return session, true
}

func (s *SessionStore) Delete(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, sessionID)
}

func (s *SessionStore) Stop() {
	select {
	case <-s.stopCh:
		return
	default:
		close(s.stopCh)
	}
}

func (s *SessionStore) cleanup() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.mu.Lock()
			for id, session := range s.sessions {
				if time.Since(session.CreatedAt) > SessionTTL {
					delete(s.sessions, id)
				}
			}
			s.mu.Unlock()
		}
	}
}

func GenerateRandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func GenerateState() (string, error) {
	bytes, err := GenerateRandomBytes(32)
	if err != nil {
		return "", err
	}
	return base64URLEncode(bytes), nil
}

func GenerateSessionID() (string, error) {
	bytes, err := GenerateRandomBytes(16)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

func GenerateCodeVerifier() (string, error) {
	bytes, err := GenerateRandomBytes(32)
	if err != nil {
		return "", err
	}
	return base64URLEncode(bytes), nil
}

func GenerateCodeChallenge(verifier string) string {
	hash := sha256.Sum256([]byte(verifier))
	return base64URLEncode(hash[:])
}

func base64URLEncode(data []byte) string {
	return strings.TrimRight(base64.URLEncoding.EncodeToString(data), "=")
}

// BuildAuthorizationURL 构建 Google OAuth 授权 URL
func BuildAuthorizationURL(state, codeChallenge string) string {
	params := url.Values{}
	params.Set("client_id", ClientID)
	params.Set("redirect_uri", RedirectURI)
	params.Set("response_type", "code")
	params.Set("scope", Scopes)
	params.Set("state", state)
	params.Set("code_challenge", codeChallenge)
	params.Set("code_challenge_method", "S256")
	params.Set("access_type", "offline")
	params.Set("prompt", "consent")
	params.Set("include_granted_scopes", "true")

	return fmt.Sprintf("%s?%s", AuthorizeURL, params.Encode())
}
