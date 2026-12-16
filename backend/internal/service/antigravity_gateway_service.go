package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	antigravityMaxRetries     = 3
	antigravityRetryBaseDelay = 1 * time.Second
	antigravityRetryMaxDelay  = 16 * time.Second

	// 限流相关常量
	// antigravityRateLimitThreshold 限流等待/切换阈值
	// - 智能重试：retryDelay < 此阈值时等待后重试，>= 此阈值时直接限流模型
	// - 预检查：剩余限流时间 < 此阈值时等待，>= 此阈值时切换账号
	antigravityRateLimitThreshold       = 7 * time.Second
	antigravitySmartRetryMinWait        = 1 * time.Second  // 智能重试最小等待时间
	antigravitySmartRetryMaxAttempts    = 1                // 智能重试最大次数（仅重试 1 次，防止重复限流/长期等待）
	antigravityDefaultRateLimitDuration = 30 * time.Second // 默认限流时间（无 retryDelay 时使用）

	// MODEL_CAPACITY_EXHAUSTED 专用重试参数
	// 模型容量不足时，所有账号共享同一容量池，切换账号无意义
	// 使用固定 1s 间隔重试，最多重试 60 次
	antigravityModelCapacityRetryMaxAttempts = 60
	antigravityModelCapacityRetryWait        = 1 * time.Second

	// Google RPC 状态和类型常量
	googleRPCStatusResourceExhausted      = "RESOURCE_EXHAUSTED"
	googleRPCStatusUnavailable            = "UNAVAILABLE"
	googleRPCTypeRetryInfo                = "type.googleapis.com/google.rpc.RetryInfo"
	googleRPCTypeErrorInfo                = "type.googleapis.com/google.rpc.ErrorInfo"
	googleRPCReasonModelCapacityExhausted = "MODEL_CAPACITY_EXHAUSTED"
	googleRPCReasonRateLimitExceeded      = "RATE_LIMIT_EXCEEDED"

	// 单账号 503 退避重试：Service 层原地重试的最大次数
	// 在 handleSmartRetry 中，对于 shouldRateLimitModel（长延迟 ≥ 7s）的情况，
	// 多账号模式下会设限流+切换账号；但单账号模式下改为原地等待+重试。
	antigravitySingleAccountSmartRetryMaxAttempts = 3

	// 单账号 503 退避重试：原地重试时单次最大等待时间
	// 防止上游返回过长的 retryDelay 导致请求卡住太久
	antigravitySingleAccountSmartRetryMaxWait = 15 * time.Second

	// 单账号 503 退避重试：原地重试的总累计等待时间上限
	// 超过此上限将不再重试，直接返回 503
	antigravitySingleAccountSmartRetryTotalMaxWait = 30 * time.Second

	// MODEL_CAPACITY_EXHAUSTED 全局去重：重试全部失败后的 cooldown 时间
	antigravityModelCapacityCooldown = 10 * time.Second
)

// antigravityPassthroughErrorMessages 透传给客户端的错误消息白名单（小写）
// 匹配时使用 strings.Contains，无需完全匹配
var antigravityPassthroughErrorMessages = []string{
	"prompt is too long",
}

// MODEL_CAPACITY_EXHAUSTED 全局去重：避免多个并发请求同时对同一模型进行容量耗尽重试
var (
	modelCapacityExhaustedMu    sync.RWMutex
	modelCapacityExhaustedUntil = make(map[string]time.Time) // modelName -> cooldown until
)

const (
	antigravityForwardBaseURLEnv  = "GATEWAY_ANTIGRAVITY_FORWARD_BASE_URL"
	antigravityFallbackSecondsEnv = "GATEWAY_ANTIGRAVITY_FALLBACK_COOLDOWN_SECONDS"
)

const antigravityProjectIDFallbackCredentialKey = "antigravity_project_id"

var errAntigravityProjectIDRequired = errors.New("该 standard-tier Antigravity 账号需配置 project_id")

// AntigravityAccountSwitchError 账号切换信号
// 当账号限流时间超过阈值时，通知上层切换账号
type AntigravityAccountSwitchError struct {
	OriginalAccountID int64
	RateLimitedModel  string
	IsStickySession   bool // 是否为粘性会话切换（决定是否缓存计费）
	// SoftHold：粘性保持生效时的软性切换信号——限流在可等待窗口内，粘性绑定保留，
	// 由上层换成可重试错误（429 + retry-after）交回客户端退避，而不是真的换号。
	SoftHold        bool
	RetryAfter      time.Duration
	StatusCode      int
	ResponseHeaders http.Header
	ResponseBody    []byte
	upstream429     *UpstreamFailoverError
}

func (e *AntigravityAccountSwitchError) Error() string {
	return fmt.Sprintf("account %d model %s rate limited, need switch",
		e.OriginalAccountID, e.RateLimitedModel)
}

// toFailoverError 保留上游响应，并显式标记软保持或硬换号，避免硬换号的 503 再被当作软故障。
// 没有上游响应的预检查信号沿用 429（软保持）或 503（硬换号）。
func (e *AntigravityAccountSwitchError) toFailoverError() *UpstreamFailoverError {
	if e.upstream429 != nil && !e.SoftHold {
		out := *e.upstream429
		out.StickyHoldHard = true
		return &out
	}
	statusCode := e.StatusCode
	headers := e.ResponseHeaders.Clone()
	soft := e.SoftHold && classifyAntigravity429(e.ResponseBody) != antigravity429QuotaExhausted
	if soft {
		if statusCode == 0 {
			statusCode = http.StatusTooManyRequests
		}
		if e.RetryAfter > 0 {
			if headers == nil {
				headers = make(http.Header)
			}
			headers.Set("retry-after", strconv.Itoa(int(math.Ceil(e.RetryAfter.Seconds()))))
		}
	} else if statusCode == 0 {
		statusCode = http.StatusServiceUnavailable
	}
	return &UpstreamFailoverError{
		StatusCode:        statusCode,
		ResponseBody:      e.ResponseBody,
		ResponseHeaders:   headers,
		ForceCacheBilling: e.IsStickySession,
		StickyHoldSoft:    soft,
		StickyHoldHard:    !soft,
	}
}

func (e *AntigravityAccountSwitchError) failoverError() *UpstreamFailoverError {
	return e.toFailoverError()
}

// IsAntigravityAccountSwitchError 检查错误是否为账号切换信号
func IsAntigravityAccountSwitchError(err error) (*AntigravityAccountSwitchError, bool) {
	var switchErr *AntigravityAccountSwitchError
	if errors.As(err, &switchErr) {
		return switchErr, true
	}
	return nil, false
}

// antigravityRetrySwitchToFailover 把二次重试（签名/预算修正等）中收到的账号切换信号
// 转为 UpstreamFailoverError，让 Handler 切换账号；不是切换信号时返回 nil。
// 与 Gemini 路径对二次重试切换信号的处理一致。
func antigravityRetrySwitchToFailover(c *gin.Context, account *Account, retryErr error) *UpstreamFailoverError {
	switchErr, ok := IsAntigravityAccountSwitchError(retryErr)
	if !ok {
		return nil
	}
	failover := switchErr.failoverError()
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		UpstreamStatusCode: failover.StatusCode,
		Kind:               "failover",
		Message:            sanitizeUpstreamErrorMessage(retryErr.Error()),
	})
	return failover
}

// PromptTooLongError 表示上游明确返回 prompt too long
type PromptTooLongError struct {
	StatusCode int
	RequestID  string
	Body       []byte
}

func (e *PromptTooLongError) Error() string {
	return fmt.Sprintf("prompt too long: status=%d", e.StatusCode)
}

// AntigravityGatewayService 处理 Antigravity 平台的 API 转发
type AntigravityGatewayService struct {
	accountRepo         AccountRepository
	tokenProvider       *AntigravityTokenProvider
	rateLimitService    *RateLimitService
	httpUpstream        HTTPUpstream
	settingService      *SettingService
	cache               GatewayCache // 用于模型级限流时清除粘性会话绑定
	schedulerSnapshot   *SchedulerSnapshotService
	internal500Cache    Internal500CounterCache // INTERNAL 500 渐进惩罚计数器
	tlsFPProfileService *TLSFingerprintProfileService
}

func (s *AntigravityGatewayService) upstreamErrorBodyReadLimit() int64 {
	limit := gatewayUpstreamErrorBodyReadLimit
	if s != nil && s.settingService != nil && s.settingService.cfg != nil && s.settingService.cfg.Gateway.LogUpstreamErrorBody && s.settingService.cfg.Gateway.LogUpstreamErrorBodyMaxBytes > int(limit) {
		limit = int64(s.settingService.cfg.Gateway.LogUpstreamErrorBodyMaxBytes)
	}
	return limit
}

func (s *AntigravityGatewayService) readUpstreamErrorBody(resp *http.Response) []byte {
	if resp == nil || resp.Body == nil {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, s.upstreamErrorBodyReadLimit()))
	return body
}

func NewAntigravityGatewayService(
	accountRepo AccountRepository,
	cache GatewayCache,
	schedulerSnapshot *SchedulerSnapshotService,
	tokenProvider *AntigravityTokenProvider,
	rateLimitService *RateLimitService,
	httpUpstream HTTPUpstream,
	settingService *SettingService,
	internal500Cache Internal500CounterCache,
) *AntigravityGatewayService {
	return &AntigravityGatewayService{
		accountRepo:       accountRepo,
		tokenProvider:     tokenProvider,
		rateLimitService:  rateLimitService,
		httpUpstream:      httpUpstream,
		settingService:    settingService,
		cache:             cache,
		schedulerSnapshot: schedulerSnapshot,
		internal500Cache:  internal500Cache,
	}
}

// GetTokenProvider 返回 token provider
func (s *AntigravityGatewayService) GetTokenProvider() *AntigravityTokenProvider {
	return s.tokenProvider
}

// SetTLSFingerprintProfileService 挂载 TLS 指纹模板服务（可选，与 OpenAIGatewayService 对齐）。
func (s *AntigravityGatewayService) SetTLSFingerprintProfileService(svc *TLSFingerprintProfileService) {
	if s == nil {
		return
	}
	s.tlsFPProfileService = svc
}

func resolveAntigravityAccountTLSProfile(svc *TLSFingerprintProfileService, account *Account) *tlsfingerprint.Profile {
	if account == nil || !account.IsTLSFingerprintEnabled() {
		return nil
	}
	// 2.37.0 Hub 实抓：官方 language server 的 ClientHello 只报 http/1.1，不再给 OAuth 账号强加 h2 ALPN；
	// 模板显式配置的 ALPNProtocols 仍原样生效。
	return svc.ResolveTLSProfile(account)
}

func (s *AntigravityGatewayService) resolveTLSProfile(account *Account) *tlsfingerprint.Profile {
	if s == nil {
		return resolveAntigravityAccountTLSProfile(nil, account)
	}
	return resolveAntigravityAccountTLSProfile(s.tlsFPProfileService, account)
}

// getLogConfig 获取上游错误日志配置
// 返回是否记录日志体和最大字节数
func (s *AntigravityGatewayService) getLogConfig() (logBody bool, maxBytes int) {
	maxBytes = 2048 // 默认值
	if s.settingService == nil || s.settingService.cfg == nil {
		return false, maxBytes
	}
	cfg := s.settingService.cfg.Gateway
	if cfg.LogUpstreamErrorBodyMaxBytes > 0 {
		maxBytes = cfg.LogUpstreamErrorBodyMaxBytes
	}
	return cfg.LogUpstreamErrorBody, maxBytes
}

// getUpstreamErrorDetail 获取上游错误详情（用于日志记录）
func (s *AntigravityGatewayService) getUpstreamErrorDetail(body []byte) string {
	logBody, maxBytes := s.getLogConfig()
	if !logBody {
		return ""
	}
	return truncateString(string(body), maxBytes)
}

// checkErrorPolicy nil 安全的包装
func (s *AntigravityGatewayService) checkErrorPolicy(ctx context.Context, account *Account, statusCode int, body []byte, requestedModel ...string) ErrorPolicyResult {
	if s.rateLimitService == nil {
		return ErrorPolicyNone
	}
	return s.rateLimitService.CheckErrorPolicy(ctx, account, statusCode, body, firstRequestedModel(requestedModel))
}

// applyErrorPolicy 应用错误策略结果，返回是否应终止当前循环及应返回的状态码。
// ErrorPolicySkipped 时 outStatus 为 500（前端约定：未命中的错误返回 500）。
func (s *AntigravityGatewayService) applyErrorPolicy(p antigravityRetryLoopParams, statusCode int, headers http.Header, respBody []byte) (handled bool, outStatus int, retErr error) {
	modelKey := resolveFinalAntigravityModelKey(p.ctx, p.account, p.requestedModel)
	switch s.checkErrorPolicy(p.ctx, p.account, statusCode, respBody, modelKey) {
	case ErrorPolicySkipped:
		if s.handleAntigravityModelRateLimitBeforePolicy(p, statusCode, headers, respBody) {
			return true, statusCode, nil
		}
		return true, http.StatusInternalServerError, nil
	case ErrorPolicyMatched:
		if s.handleAntigravityModelRateLimitBeforePolicy(p, statusCode, headers, respBody) {
			return true, statusCode, nil
		}
		_ = p.handleError(p.ctx, p.prefix, p.account, statusCode, headers, respBody,
			p.requestedModel, p.groupID, p.sessionHash, p.isStickySession)
		return true, statusCode, nil
	case ErrorPolicyTempUnscheduled:
		slog.Info("temp_unschedulable_matched",
			"prefix", p.prefix, "status_code", statusCode, "account_id", p.account.ID)
		return true, statusCode, &AntigravityAccountSwitchError{
			OriginalAccountID: p.account.ID,
			RateLimitedModel:  p.requestedModel,
			IsStickySession:   p.isStickySession,
			StatusCode:        statusCode,
			ResponseHeaders:   headers.Clone(),
			ResponseBody:      respBody,
		}
	}
	return false, statusCode, nil
}

func (s *AntigravityGatewayService) handleAntigravityModelRateLimitBeforePolicy(p antigravityRetryLoopParams, statusCode int, headers http.Header, respBody []byte) bool {
	if statusCode != http.StatusTooManyRequests && statusCode != http.StatusServiceUnavailable {
		return false
	}
	if p.account == nil || p.account.Platform != PlatformAntigravity {
		return false
	}
	_, shouldRateLimitModel, waitDuration, modelName, isModelCapacityExhausted := shouldTriggerAntigravitySmartRetry(p.account, respBody)
	if isModelCapacityExhausted || !shouldRateLimitModel || strings.TrimSpace(modelName) == "" {
		return false
	}
	rateLimitDuration := waitDuration
	if rateLimitDuration <= 0 {
		rateLimitDuration = antigravityDefaultRateLimitDuration
	}
	resetAt := time.Now().Add(rateLimitDuration)
	if retryAt := antigravity429RetryAt(statusCode, headers, respBody); retryAt.After(resetAt) {
		resetAt = retryAt
	}
	if !s.setAntigravityModelRateLimits(p.ctx, p.accountRepo, p.account, modelName, p.prefix, statusCode, resetAt, false, antigravityModelRateLimitReason(respBody)) {
		return false
	}
	s.clearStickySession(p.ctx, p.groupID, p.sessionHash)
	logger.LegacyPrintf("service.antigravity_gateway", "%s status=%d model_rate_limited_before_error_policy model=%s account=%d reset_in=%v",
		p.prefix, statusCode, modelName, p.account.ID, rateLimitDuration)
	return true
}

// mapAntigravityModel 获取映射后的模型名
// 完全依赖映射配置：账户映射（通配符）→ 默认映射兜底（DefaultAntigravityModelMapping）
// 注意：返回空字符串表示模型不被支持，调度时会过滤掉该账号
func mapAntigravityModel(account *Account, requestedModel string) string {
	if account == nil {
		return ""
	}
	requestedModel = strings.TrimPrefix(requestedModel, "models/")

	// ResolveMappedModel distinguishes a configured identity from a miss in
	// one lookup. Avoid computing the catalog signature again for every match.
	if mapped, matched := account.ResolveMappedModel(requestedModel); matched {
		return mapped
	}
	if account.antigravityWhitelistEnabled() && account.IsModelSupported(requestedModel) {
		return requestedModel
	}
	return ""
}

// getMappedModel 获取映射后的模型名
// 完全依赖映射配置：账户映射（通配符）→ 默认映射兜底
func (s *AntigravityGatewayService) getMappedModel(account *Account, requestedModel string) string {
	return s.getMappedModelForThinkingLevel(account, requestedModel, "")
}

// getMappedModelForThinkingLevel 在常规映射之前先把裸 Claude / Gemini 模型名
// （gemini-3.x-flash）解析到上游目录里真实存在的 -low/-medium/-high/-tiered 变体。
// Antigravity 目录只登记带后缀的变体，裸名直接转发会被上游以
// 404 "Requested entity was not found." 拒绝，因此所有转发入口都必须经过这一步。
// thinkingLevel 为空时按 high 兜底；调用方可按自身协议传入推导出的档位。
func (s *AntigravityGatewayService) getMappedModelForThinkingLevel(account *Account, requestedModel string, thinkingLevel string) string {
	return mapAntigravityModelForTier(account, requestedModel, thinkingLevel)
}

// Resolve the default tier as well as explicit effort before classifying a
// model. The route, cooldown and outbound request must agree on the same ID.
func mapAntigravityModelForTier(account *Account, requestedModel, thinkingLevel string) string {
	if mapped, ok := resolveGeminiThinkingVariantForLevel(account, requestedModel, thinkingLevel); ok {
		return mapped
	}
	return mapAntigravityModel(account, requestedModel)
}

func resolveAntigravityProjectID(account *Account) (string, error) {
	if account == nil {
		return "", errAntigravityProjectIDRequired
	}
	if projectID := strings.TrimSpace(account.GetCredential("project_id")); projectID != "" {
		return projectID, nil
	}
	if projectID := strings.TrimSpace(account.GetCredential(antigravityProjectIDFallbackCredentialKey)); projectID != "" {
		return projectID, nil
	}
	if projectID := strings.TrimSpace(account.GetExtraString(antigravityProjectIDFallbackCredentialKey)); projectID != "" {
		return projectID, nil
	}
	return "", errAntigravityProjectIDRequired
}

// applyThinkingModelSuffix 在请求开启 thinking、且默认映射里存在「模型名-thinking」时补上后缀。
func applyThinkingModelSuffix(mappedModel string, thinkingEnabled bool) string {
	if !thinkingEnabled || mappedModel == "" || strings.HasSuffix(mappedModel, "-thinking") {
		return mappedModel
	}
	candidate := mappedModel + "-thinking"
	if _, ok := domain.DefaultAntigravityModelMapping[candidate]; ok {
		return candidate
	}
	for _, target := range domain.DefaultAntigravityModelMapping {
		if target == candidate {
			return candidate
		}
	}
	return mappedModel
}

// IsModelSupported 检查模型是否被支持
// 所有 claude- 和 gemini- 前缀的模型都能通过映射或透传支持
func (s *AntigravityGatewayService) IsModelSupported(requestedModel string) bool {
	return strings.HasPrefix(requestedModel, "claude-") ||
		strings.HasPrefix(requestedModel, "gemini-")
}

// TestConnectionImage 测试连接返回的图片输出
type TestConnectionImage struct {
	URL      string // data: URL，可直接在前端预览
	MimeType string
}

// TestConnectionResult 测试连接结果
type TestConnectionResult struct {
	Text        string                // 响应文本（非思考正文）
	Thinking    string                // 思考过程文本（thought=true 拆分输出）
	Images      []TestConnectionImage // 图片输出（图像生成模型）
	MappedModel string                // 实际使用的模型
}

// shouldUseAntigravityGeminiTestRequest 按映射后的上游模型决定测试请求格式：
// 别名映射到 Gemini 走 Gemini 原生格式，Gemini 风格别名映射到 Claude 走 Claude 格式。
func shouldUseAntigravityGeminiTestRequest(_, mappedModel string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(mappedModel)), "gemini-")
}

// TestConnection 测试 Antigravity 账号连接。
// 复用 antigravityRetryLoop 的完整重试 / credits overages / 智能重试逻辑，
// 与真实调度行为一致。差异：不做账号切换（测试指定账号）、不记录 ops 错误。
func (s *AntigravityGatewayService) TestConnection(ctx context.Context, account *Account, modelID string, prompt string) (*TestConnectionResult, error) {
	return s.TestConnectionWithOptions(ctx, account, modelID, prompt, "")
}

// TestConnectionWithOptions 测试 Antigravity 账号连接并支持显式指定思考深度（minimal/low/medium/high/none）。
func (s *AntigravityGatewayService) TestConnectionWithOptions(ctx context.Context, account *Account, modelID string, prompt string, thinkingLevel string) (*TestConnectionResult, error) {
	ctx = withAntigravityDevice(ctx, account)

	// 获取 token
	if s.tokenProvider == nil {
		return nil, errors.New("antigravity token provider not configured")
	}
	accessToken, err := s.tokenProvider.GetAccessToken(ctx, account)
	if err != nil {
		return nil, fmt.Errorf("获取 access_token 失败: %w", err)
	}

	projectID, err := resolveAntigravityProjectID(account)
	if err != nil {
		return nil, err
	}

	// 模型映射：结合显式思考档位（保留 xhigh / max）或模型后缀选择真实上游变体
	preferredLevel := strings.TrimSpace(thinkingLevel)
	if normalized, disabled, ok := antigravity.NormalizeGeminiThinkingTier(preferredLevel); ok {
		if disabled {
			preferredLevel = "low"
		} else {
			preferredLevel = normalized
		}
	}
	mappedModel := s.getMappedModelForThinkingLevel(account, modelID, preferredLevel)
	if mappedModel == "" {
		return nil, fmt.Errorf("model %s not in whitelist", modelID)
	}

	// 构建请求体
	var requestBody []byte
	if shouldUseAntigravityGeminiTestRequest(modelID, mappedModel) {
		requestBody, err = s.buildGeminiTestRequestWithThinking(projectID, modelID, mappedModel, prompt, thinkingLevel)
	} else {
		requestBody, err = s.buildClaudeTestRequest(projectID, mappedModel, prompt)
	}
	if err != nil {
		return nil, fmt.Errorf("构建请求失败: %w", err)
	}

	// 代理 URL（fail-closed：分配了代理但不可用时拒绝直连，避免出口 IP 泄漏）
	proxyURL, proxyErr := account.ProxyURLForOutbound()
	if proxyErr != nil {
		return nil, proxyErr
	}

	// 复用 antigravityRetryLoop：完整的重试 / credits overages / 智能重试
	prefix := fmt.Sprintf("[antigravity-Test] account=%d(%s)", account.ID, account.Name)
	p := antigravityRetryLoopParams{
		ctx:            ctx,
		prefix:         prefix,
		account:        account,
		proxyURL:       proxyURL,
		accessToken:    accessToken,
		action:         "streamGenerateContent",
		body:           requestBody,
		c:              nil, // 无 gin.Context → 跳过 ops 追踪
		httpUpstream:   s.httpUpstream,
		settingService: s.settingService,
		accountRepo:    s.accountRepo,
		requestedModel: modelID,
		handleError:    testConnectionHandleError,
	}

	result, err := s.antigravityRetryLoop(p)
	if err != nil {
		// AccountSwitchError → 测试时不切换账号，返回友好提示
		var switchErr *AntigravityAccountSwitchError
		if errors.As(err, &switchErr) {
			return nil, fmt.Errorf("该账号模型 %s 当前限流中，请稍后重试", switchErr.RateLimitedModel)
		}
		return nil, err
	}

	if result == nil || result.resp == nil {
		return nil, errors.New("upstream returned empty response")
	}
	defer func() { _ = result.resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(result.resp.Body, s.upstreamErrorBodyReadLimit()))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if result.resp.StatusCode >= 400 {
		return nil, fmt.Errorf("API 返回 %d: %s", result.resp.StatusCode, string(respBody))
	}

	text, thinking, images := extractTestPartsFromSSEResponse(respBody)
	return &TestConnectionResult{
		Text:        text,
		Thinking:    thinking,
		Images:      images,
		MappedModel: mappedModel,
	}, nil
}

// testConnectionHandleError 是 TestConnection 使用的轻量 handleError 回调。
// 仅记录日志，不做 ops 错误追踪或粘性会话清除。
func testConnectionHandleError(
	_ context.Context, prefix string, account *Account,
	statusCode int, _ http.Header, body []byte,
	requestedModel string, _ int64, _ string, _ bool,
) *handleModelRateLimitResult {
	logger.LegacyPrintf("service.antigravity_gateway",
		"%s test_handle_error status=%d model=%s account=%d body=%s",
		prefix, statusCode, requestedModel, account.ID, truncateForLog(body, 200))
	return nil
}

// buildGeminiTestRequestWithThinking 构建 Gemini 格式测试请求，支持显式思考深度与 Gemini 4 思考配置。
// prompt 为空时用内置默认；图像模型走图片生成路径（不限输出 token，与 AI Studio 测试一致）。
func (s *AntigravityGatewayService) buildGeminiTestRequestWithThinking(projectID, originalModel, mappedModel, prompt, thinkingLevel string) ([]byte, error) {
	if isImageGenerationModel(mappedModel) {
		imagePrompt := strings.TrimSpace(prompt)
		if imagePrompt == "" {
			imagePrompt = defaultGeminiImageTestPrompt
		}
		payload := map[string]any{
			"contents": []map[string]any{
				{
					"role":  "user",
					"parts": []map[string]any{{"text": imagePrompt}},
				},
			},
			// Antigravity 上游要求必须包含身份提示词
			"systemInstruction": map[string]any{
				"parts": []map[string]any{
					{"text": antigravity.GetDefaultIdentityPatch()},
				},
			},
			"generationConfig": map[string]any{
				"responseModalities": []string{"TEXT", "IMAGE"},
				"imageConfig":        map[string]any{"aspectRatio": "1:1"},
			},
		}
		payloadBytes, _ := json.Marshal(payload)
		return s.wrapV1InternalRequest(projectID, mappedModel, payloadBytes)
	}

	textPrompt := antigravityTestPrompt(prompt)
	maxOut := antigravityTestMaxOutputTokens
	genCfg := map[string]any{
		"maxOutputTokens": maxOut,
	}
	// 对 Gemini 4 / Gemini 思考模型显式适配 thinkingConfig，并预留思考+正文的 token 空间。
	explicitLevel := strings.TrimSpace(thinkingLevel)
	if explicitLevel != "" || antigravity.IsGemini4Model(mappedModel) || antigravity.HasGeminiThinkingVariantSuffix(originalModel) || antigravity.HasGeminiThinkingVariantSuffix(mappedModel) {
		level, disabled, ok := antigravity.NormalizeGeminiThinkingLevel(explicitLevel)
		if !ok {
			if variant, hasSuffix := antigravity.SplitGeminiThinkingVariant(originalModel); hasSuffix && variant.ThinkingLevel != "" {
				level = variant.ThinkingLevel
			} else if variant, hasSuffix := antigravity.SplitGeminiThinkingVariant(mappedModel); hasSuffix && variant.ThinkingLevel != "" {
				level = variant.ThinkingLevel
			} else {
				level = "high"
			}
		}
		if tc := antigravity.BuildGeminiThinkingConfigMap(mappedModel, level, disabled, nil, !disabled); tc != nil {
			genCfg["thinkingConfig"] = tc
			if !disabled {
				genCfg["maxOutputTokens"] = antigravityThinkingTestMaxOutputTokens
			}
		}
	}
	payload := map[string]any{
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]any{{"text": textPrompt}},
			},
		},
		// Antigravity 上游要求必须包含身份提示词
		"systemInstruction": map[string]any{
			"parts": []map[string]any{
				{"text": antigravity.GetDefaultIdentityPatch()},
			},
		},
		// thinking 模型会把输出额度先花在思考上，maxOutputTokens=1 时拿不到任何
		// 可见文本，测试弹窗只剩“测试成功”；给足一次短回复的空间。
		"generationConfig": genCfg,
		"toolConfig": map[string]any{
			"functionCallingConfig": map[string]any{
				"mode": "VALIDATED",
			},
		},
	}
	payloadBytes, _ := json.Marshal(payload)
	return s.wrapV1InternalRequest(projectID, mappedModel, payloadBytes)
}

// buildClaudeTestRequest 构建 Claude 格式测试请求并转换为 Gemini 格式
// 与其他平台一致：发送管理员输入的提示词（默认 "hi"）；MaxTokens 给足一次短回复的空间，
// 否则 thinking 模型 1 个 token 全耗在思考上，测试结果没有可见输出。
func (s *AntigravityGatewayService) buildClaudeTestRequest(projectID, mappedModel, prompt string) ([]byte, error) {
	content, err := json.Marshal(antigravityTestPrompt(prompt))
	if err != nil {
		return nil, err
	}
	claudeReq := &antigravity.ClaudeRequest{
		Model: mappedModel,
		Messages: []antigravity.ClaudeMessage{
			{
				Role:    "user",
				Content: json.RawMessage(content),
			},
		},
		MaxTokens: antigravityTestMaxOutputTokens,
		Stream:    false,
	}
	return antigravity.TransformClaudeToGemini(claudeReq, projectID, mappedModel)
}

func (s *AntigravityGatewayService) getClaudeTransformOptions(ctx context.Context) antigravity.TransformOptions {
	opts := antigravity.DefaultTransformOptions()
	if group, ok := ctx.Value(ctxkey.Group).(*Group); ok && group != nil {
		opts.EnableMCPXML = group.MCPXMLInject
	}
	if s.settingService == nil {
		return opts
	}
	opts.EnableIdentityPatch = s.settingService.IsIdentityPatchEnabled(ctx)
	opts.IdentityPatch = s.settingService.GetIdentityPatchPrompt(ctx)
	return opts
}

func antigravityAccountSessionSeed(account *Account) string {
	if account == nil {
		return ""
	}
	if account.ID > 0 {
		return "ag-acct-" + strconv.FormatInt(account.ID, 10)
	}
	if proj := strings.TrimSpace(account.GetCredential("project_id")); proj != "" {
		return "ag-proj-" + proj
	}
	if email := strings.TrimSpace(account.GetCredential("email")); email != "" {
		return "ag-email-" + email
	}
	return ""
}

func extractDownstreamSessionHint(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	for _, key := range []string{"session_id", "x-claude-code-session-id", "conversation_id", "x-session-id"} {
		if v := strings.TrimSpace(c.GetHeader(key)); v != "" {
			return v
		}
	}
	return ""
}

func (s *AntigravityGatewayService) getClaudeTransformOptionsForAccount(
	ctx context.Context,
	c *gin.Context,
	account *Account,
) antigravity.TransformOptions {
	opts := s.getClaudeTransformOptions(ctx)
	opts.SanitizeSessionID = true
	opts.ClientSessionHint = extractDownstreamSessionHint(c)
	if account != nil {
		opts.ClientProfile = account.AntigravityClientProfile()
		opts.AccountSessionSeed = antigravityAccountSessionSeed(account)
		opts.MaskSessionID = account.IsSessionIDMaskingEnabled()
	}
	return opts
}

// antigravityTestMaxOutputTokens 测试连接的输出 token 上限：
// 足够普通模型给出一句短回复，又不至于消耗过多配额。
const antigravityTestMaxOutputTokens = 512

// antigravityThinkingTestMaxOutputTokens 为启用 thinking 的 Gemini 4 / 思考变体模型预留更高上限，
// 避免思考过程耗尽 512 token 导致正文为空。
const antigravityThinkingTestMaxOutputTokens = 2048

// antigravityTestPrompt 返回管理员输入的测试提示词，为空时与其他平台一样用默认提示词（"hi"）。
func antigravityTestPrompt(prompt string) string {
	if trimmed := strings.TrimSpace(prompt); trimmed != "" {
		return trimmed
	}
	return defaultGeminiTextTestPrompt
}

// extractTestPartsFromSSEResponse 从 SSE 流式响应中分别提取正文、思考过程（thought=true）与图片。
func extractTestPartsFromSSEResponse(respBody []byte) (string, string, []TestConnectionImage) {
	var texts []string
	var thoughtTexts []string
	var images []TestConnectionImage
	lines := bytes.Split(respBody, []byte("\n"))

	for _, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}

		// 跳过 SSE 前缀
		if bytes.HasPrefix(line, []byte("data:")) {
			line = bytes.TrimPrefix(line, []byte("data:"))
			line = bytes.TrimSpace(line)
		}

		// 跳过非 JSON 行
		if len(line) == 0 || line[0] != '{' {
			continue
		}

		// 解析 JSON
		var data map[string]any
		if err := json.Unmarshal(line, &data); err != nil {
			continue
		}

		// 尝试从 response.candidates[0].content.parts[] 提取
		response, ok := data["response"].(map[string]any)
		if !ok {
			// 尝试直接从 candidates 提取（某些响应格式）
			response = data
		}

		candidates, ok := response["candidates"].([]any)
		if !ok || len(candidates) == 0 {
			continue
		}

		candidate, ok := candidates[0].(map[string]any)
		if !ok {
			continue
		}

		content, ok := candidate["content"].(map[string]any)
		if !ok {
			continue
		}

		parts, ok := content["parts"].([]any)
		if !ok {
			continue
		}

		for _, part := range parts {
			partMap, ok := part.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := partMap["text"].(string); ok && text != "" {
				if thought, _ := partMap["thought"].(bool); thought {
					thoughtTexts = append(thoughtTexts, text)
				} else {
					texts = append(texts, text)
				}
			}
			if inlineData, ok := partMap["inlineData"].(map[string]any); ok {
				mimeType, _ := inlineData["mimeType"].(string)
				imageData, _ := inlineData["data"].(string)
				if strings.HasPrefix(strings.ToLower(mimeType), "image/") && imageData != "" {
					images = append(images, TestConnectionImage{
						URL:      fmt.Sprintf("data:%s;base64,%s", mimeType, imageData),
						MimeType: mimeType,
					})
				}
			}
		}
	}

	return strings.Join(texts, ""), strings.Join(thoughtTexts, ""), images
}

// injectIdentityPatchToGeminiMap 原地为 Gemini 请求 map 注入身份提示词（避免重复 Unmarshal/Marshal）。
func injectIdentityPatchToGeminiMap(request map[string]any) {
	if request == nil {
		return
	}
	// 先中和客户端自带的过时身份声明，再检查是否已包含 Antigravity 身份提示词。
	identityFound := false
	if sysInst, ok := request["systemInstruction"].(map[string]any); ok {
		if parts, ok := sysInst["parts"].([]any); ok {
			for _, part := range parts {
				if partMap, ok := part.(map[string]any); ok {
					if text, ok := partMap["text"].(string); ok {
						neutral := antigravity.NeutralizeSystemIdentity(text)
						if neutral != text {
							partMap["text"] = neutral
						}
						if strings.Contains(neutral, "You are Antigravity") {
							identityFound = true
						}
					}
				}
			}
		}
	}
	if identityFound {
		return
	}

	newPart := map[string]any{"text": antigravity.GetDefaultIdentityPatch()}
	if existing, ok := request["systemInstruction"].(map[string]any); ok {
		if parts, ok := existing["parts"].([]any); ok {
			merged := make([]any, 0, len(parts)+1)
			merged = append(merged, newPart)
			merged = append(merged, parts...)
			existing["parts"] = merged
		} else {
			existing["parts"] = []any{newPart}
		}
	} else {
		request["systemInstruction"] = map[string]any{
			"parts": []any{newPart},
		}
	}
}

// cleanGeminiRequestMap 原地清理 Gemini 请求 map 中的工具 Schema 与结构化输出 Schema。
func cleanGeminiRequestMap(payload map[string]any) bool {
	if payload == nil {
		return false
	}
	// 结构化输出：Antigravity 静默忽略 responseJsonSchema，改写为 responseSchema。
	modified := normalizeGeminiResponseSchema(payload)
	tools, ok := payload["tools"].([]any)
	if !ok || len(tools) == 0 {
		return modified
	}
	for _, t := range tools {
		toolMap, ok := t.(map[string]any)
		if !ok {
			continue
		}
		var funcs []any
		if f, ok := toolMap["functionDeclarations"].([]any); ok {
			funcs = f
		} else if f, ok := toolMap["function_declarations"].([]any); ok {
			funcs = f
		}
		for _, f := range funcs {
			funcMap, ok := f.(map[string]any)
			if !ok {
				continue
			}
			if params, ok := funcMap["parameters"].(map[string]any); ok {
				antigravity.DeepCleanUndefined(params)
				funcMap["parameters"] = antigravity.CleanJSONSchema(params)
				modified = true
			}
		}
	}
	return modified
}

// enableMixedGeminiToolsInMap 原地消解内置搜索/代码执行工具与客户端 functionDeclarations 的混用冲突（#6464）。
func enableMixedGeminiToolsInMap(request map[string]any) bool {
	if request == nil {
		return false
	}
	tools, ok := request["tools"].([]any)
	if !ok || len(tools) == 0 {
		return false
	}
	hasFunctionDeclarations := false
	for _, rawTool := range tools {
		tool, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		if declarations, hasFunctions := tool["functionDeclarations"].([]any); hasFunctions && len(declarations) > 0 {
			hasFunctionDeclarations = true
			break
		}
	}
	if !hasFunctionDeclarations {
		return false
	}

	filtered := make([]any, 0, len(tools))
	droppedBuiltin := false
	for _, rawTool := range tools {
		tool, ok := rawTool.(map[string]any)
		if !ok {
			filtered = append(filtered, rawTool)
			continue
		}
		if _, hasSearch := tool["googleSearch"]; hasSearch {
			delete(tool, "googleSearch")
			droppedBuiltin = true
		}
		if _, hasCodeExecution := tool["codeExecution"]; hasCodeExecution {
			delete(tool, "codeExecution")
			droppedBuiltin = true
		}
		if len(tool) == 0 {
			continue
		}
		filtered = append(filtered, tool)
	}
	if !droppedBuiltin {
		return false
	}
	request["tools"] = filtered
	if toolConfig, ok := request["toolConfig"].(map[string]any); ok {
		delete(toolConfig, "includeServerSideToolInvocations")
		delete(toolConfig, "include_server_side_tool_invocations")
		if len(toolConfig) == 0 {
			delete(request, "toolConfig")
		}
	}
	return true
}

func ensureGeminiFunctionCallThoughtSignaturesInMap(payload map[string]any) {
	if payload == nil {
		return
	}
	contentsAny, ok := payload["contents"].([]any)
	if !ok || len(contentsAny) == 0 {
		return
	}
	for _, c := range contentsAny {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		partsAny, ok := cm["parts"].([]any)
		if !ok || len(partsAny) == 0 {
			continue
		}
		for _, p := range partsAny {
			pm, ok := p.(map[string]any)
			if !ok || pm == nil {
				continue
			}
			if fc, ok := pm["functionCall"].(map[string]any); !ok || fc == nil {
				continue
			}
			ts, _ := pm["thoughtSignature"].(string)
			if strings.TrimSpace(ts) == "" {
				pm["thoughtSignature"] = geminiDummyThoughtSignature
			}
		}
	}
}

func extractFirstGeminiUserText(request map[string]any) string {
	if request == nil {
		return ""
	}
	contents, ok := request["contents"].([]any)
	if !ok {
		return ""
	}
	for _, rawContent := range contents {
		cm, ok := rawContent.(map[string]any)
		if !ok {
			continue
		}
		role, _ := cm["role"].(string)
		if role != "" && role != "user" {
			continue
		}
		parts, ok := cm["parts"].([]any)
		if !ok || len(parts) == 0 {
			continue
		}
		if pm, ok := parts[0].(map[string]any); ok {
			if text, _ := pm["text"].(string); text != "" {
				return text
			}
		}
	}
	return ""
}

func ensureGeminiRequestSessionID(request map[string]any, account *Account, clientSessionHint string) {
	if request == nil {
		return
	}
	rawBodyHint, _ := request["sessionId"].(string)
	rawHint := strings.TrimSpace(rawBodyHint)
	if rawHint == "" {
		rawHint = strings.TrimSpace(clientSessionHint)
	}
	mask := account != nil && account.IsSessionIDMaskingEnabled()
	// 2.37.0 Hub 实抓：生成请求总是携带 sessionId（有符号 int64 十进制）。没有下游会话线索时按账号种子
	// + 首条用户消息派生，同一对话稳定、不同账号隔离；开启 15 分钟伪装时整个账号共用一个会话 ID。
	seed := antigravityAccountSessionSeed(account)
	request["sessionId"] = antigravity.DeriveAntigravitySessionID(
		rawHint,
		extractFirstGeminiUserText(request),
		seed,
		mask,
		true,
	)
}

// prepareGeminiRequestPayload 单遍解析并原地完成身份补丁注入、Schema 清洗、混合工具冲突调和与会话 ID 规范化。
func prepareGeminiRequestPayload(body []byte, account *Account, clientSessionHint string, ensureFuncThoughtSig bool) (map[string]any, error) {
	var request map[string]any
	if err := json.Unmarshal(body, &request); err != nil {
		return nil, fmt.Errorf("解析 Gemini 请求失败: %w", err)
	}
	if request == nil {
		request = make(map[string]any)
	}
	prepareGeminiRequestMap(request, account, clientSessionHint, ensureFuncThoughtSig)
	return request, nil
}

func prepareGeminiRequestMap(request map[string]any, account *Account, clientSessionHint string, ensureFuncThoughtSig bool) {
	if ensureFuncThoughtSig {
		ensureGeminiFunctionCallThoughtSignaturesInMap(request)
	}
	injectIdentityPatchToGeminiMap(request)
	cleanGeminiRequestMap(request)
	enableMixedGeminiToolsInMap(request)
	ensureGeminiRequestSessionID(request, account, clientSessionHint)
}

func marshalWrappedV1InternalRequest(projectID, model, clientProfile string, request any) ([]byte, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil, errAntigravityProjectIDRequired
	}
	identity := antigravityAgentIdentityForPayload(request, model, clientProfile)
	// CLI（agy 1.5.23）与 App（Hub 2.37.0）都发送 labels，只有 trajectory_source 不同（实抓）。
	if m, ok := request.(map[string]any); ok && identity.Labels != nil {
		if _, exists := m["labels"]; !exists {
			m["labels"] = identity.Labels
		}
	}
	if m, ok := request.(map[string]any); ok && m != nil {
		// map 经 json.Marshal 会按字母序输出，改为按实抓顺序流式编码 request 内层字段。
		return marshalWrappedV1InternalRequestMap(projectID, identity.RequestID, model, m)
	}
	// 结构体字段顺序即 JSON 输出顺序，与 2.37.0 Hub、agy 1.5.23 实抓一致。
	wrapped := struct {
		Project     string `json:"project"`
		RequestID   string `json:"requestId"`
		Request     any    `json:"request"`
		Model       string `json:"model"`
		UserAgent   string `json:"userAgent"`
		RequestType string `json:"requestType"`
	}{
		Project:     projectID,
		RequestID:   identity.RequestID,
		Request:     request,
		Model:       model,
		UserAgent:   "antigravity", // 固定值，与官方客户端一致
		RequestType: "agent",
	}
	return json.Marshal(wrapped)
}

// wrapV1InternalRequest 包装请求为 v1internal 格式
func (s *AntigravityGatewayService) wrapV1InternalRequest(projectID, model string, originalBody []byte) ([]byte, error) {
	var request any
	if err := json.Unmarshal(originalBody, &request); err != nil {
		return nil, fmt.Errorf("解析请求体失败: %w", err)
	}
	return marshalWrappedV1InternalRequest(projectID, model, antigravity.ClientProfileCLI, request)
}

// unwrapV1InternalResponse 解包 v1internal 响应
// 使用 gjson 零拷贝提取 response 字段，避免 Unmarshal+Marshal 双重开销
func (s *AntigravityGatewayService) unwrapV1InternalResponse(body []byte) ([]byte, error) {
	result := gjson.GetBytes(body, "response")
	if result.Exists() {
		return []byte(result.Raw), nil
	}
	return body, nil
}

// antigravityAgentIdentityForPayload 为原生 Gemini 请求构造官方同形的 requestId 与 labels：
// 对话键取 sessionId + 首条用户消息，步号取用户消息条数（见 antigravity.BuildAgentRequestIdentity）。
func antigravityAgentIdentityForPayload(request any, model, clientProfile string) antigravity.AgentRequestIdentity {
	key, turns := "", 1
	if m, ok := request.(map[string]any); ok {
		sessionID, _ := m["sessionId"].(string)
		key = sessionID + "\x00" + extractFirstGeminiUserText(m)
		turns = countGeminiUserContents(m)
	}
	return antigravity.BuildAgentRequestIdentity(key, turns, model, clientProfile, time.Now())
}

func countGeminiUserContents(request map[string]any) int {
	contents, _ := request["contents"].([]any)
	n := 0
	for _, raw := range contents {
		if c, ok := raw.(map[string]any); ok {
			if role, _ := c["role"].(string); role == "user" || role == "" {
				n++
			}
		}
	}
	return n
}
