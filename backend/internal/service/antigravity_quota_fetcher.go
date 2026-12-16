package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
)

const (
	forbiddenTypeValidation = "validation"
	forbiddenTypeViolation  = "violation"
	forbiddenTypeForbidden  = "forbidden"

	// 机器可读的错误码
	errorCodeForbidden          = "forbidden"
	errorCodeUnauthenticated    = "unauthenticated"
	errorCodeAccessTokenExpired = "access_token_expired"
	errorCodeRateLimited        = "rate_limited"
	errorCodeNetworkError       = "network_error"
)

// AntigravityQuotaFetcher 从 Antigravity API 获取额度
type AntigravityQuotaFetcher struct {
	proxyRepo           ProxyRepository
	cfg                 *config.Config
	tlsFPProfileService *TLSFingerprintProfileService
}

// NewAntigravityQuotaFetcher 创建 AntigravityQuotaFetcher
func NewAntigravityQuotaFetcher(proxyRepo ProxyRepository, cfg *config.Config) *AntigravityQuotaFetcher {
	return &AntigravityQuotaFetcher{proxyRepo: proxyRepo, cfg: cfg}
}

// SetTLSFingerprintProfileService 挂载 TLS 指纹模板服务（可选）。
func (f *AntigravityQuotaFetcher) SetTLSFingerprintProfileService(svc *TLSFingerprintProfileService) {
	if f == nil {
		return
	}
	f.tlsFPProfileService = svc
}

func (f *AntigravityQuotaFetcher) resolveTLSProfile(account *Account) *tlsfingerprint.Profile {
	if f == nil {
		return resolveAntigravityAccountTLSProfile(nil, account)
	}
	return resolveAntigravityAccountTLSProfile(f.tlsFPProfileService, account)
}

// CanFetch 检查是否可以获取此账户的额度
func (f *AntigravityQuotaFetcher) CanFetch(account *Account) bool {
	if account.Platform != PlatformAntigravity {
		return false
	}
	accessToken := account.GetCredential("access_token")
	return accessToken != ""
}

// FetchQuota 获取 Antigravity 账户额度信息
func (f *AntigravityQuotaFetcher) FetchQuota(ctx context.Context, account *Account, proxyURL string) (*QuotaResult, error) {
	ctx = withAntigravityDevice(ctx, account)
	accessToken := account.GetCredential("access_token")
	projectID := resolveAntigravityAccountProjectID(account)

	var accountID int64
	if account != nil {
		accountID = account.ID
	}
	client, err := antigravity.NewClientForAccount(proxyURL, accountID, f.resolveTLSProfile(account))
	if err != nil {
		return nil, fmt.Errorf("create antigravity client failed: %w", err)
	}
	if accountID <= 0 {
		defer client.CloseIdleConnections()
	}

	// 调用 API 获取配额。Google 按端点分别计配额：优先查询该账号实际转发的端点
	// （付费档 daily、其余 prod），仅在鉴权失败 / 空目录时才降级到其余端点。
	modelsURLs, fallbackOnAuthError := resolveAntigravityQuotaBaseURLs(account)
	modelsResp, modelsRaw, err := client.FetchAvailableModelsWithURLs(
		ctx,
		accessToken,
		projectID,
		resolveModelsListReadLimit(f.cfg),
		modelsURLs,
		fallbackOnAuthError,
	)
	if err != nil {
		// 403 Forbidden: 不报错，返回 is_forbidden 标记
		var forbiddenErr *antigravity.ForbiddenError
		if errors.As(err, &forbiddenErr) {
			now := time.Now()
			fbType := classifyForbiddenType(forbiddenErr.Body)
			return &QuotaResult{
				UsageInfo: &UsageInfo{
					UpdatedAt:       &now,
					IsForbidden:     true,
					ForbiddenReason: forbiddenErr.Body,
					ForbiddenType:   fbType,
					ValidationURL:   extractValidationURL(forbiddenErr.Body),
					NeedsVerify:     fbType == forbiddenTypeValidation,
					IsBanned:        fbType == forbiddenTypeViolation,
					ErrorCode:       errorCodeForbidden,
				},
			}, nil
		}
		// 双跑：旧模型接口失败时，摘要里仍可能有带剩余比例的分组。
		// 401/429 表明当前凭据已被拒绝或限流，不再用同一 token 重复请求摘要接口。
		if !isAntigravityQuotaAuthOrRateLimitError(err) {
			if info := f.usageInfoFromQuotaSummary(ctx, client, accessToken, projectID); info != nil {
				return &QuotaResult{UsageInfo: info}, nil
			}
		}
		return nil, err
	}

	// 同步刷新账号实时上游模型观测与缓存，使配额探测同时完成模型目录同步
	recordAntigravityAvailableModelsFromQuota(account, modelsResp)

	// 调用 LoadCodeAssist 获取订阅等级和 AI Credits 余额（非关键路径，失败不影响主流程）
	tierRaw, tierNormalized, loadResp := f.fetchSubscriptionTier(ctx, client, accessToken)

	// 转换为 UsageInfo
	usageInfo := f.buildUsageInfo(modelsResp, tierRaw, tierNormalized, loadResp)
	summary, summaryErr := client.RetrieveUserQuotaSummary(ctx, accessToken, projectID, resolveModelsListReadLimit(f.cfg))
	if summaryErr != nil {
		slog.Warn("antigravity quota summary unavailable", "error", summaryErr)
	} else {
		applyAntigravityQuotaSummary(usageInfo, summary)
	}

	return &QuotaResult{
		UsageInfo: usageInfo,
		Raw:       modelsRaw,
	}, nil
}

// usageInfoFromQuotaSummary 在 fetchAvailableModels 失败时，用摘要里带剩余比例的桶组装额度。
// 摘要没有可用桶时返回 nil，调用方保持原来的错误。
func (f *AntigravityQuotaFetcher) usageInfoFromQuotaSummary(ctx context.Context, client *antigravity.Client, accessToken, projectID string) *UsageInfo {
	summary, err := client.RetrieveUserQuotaSummary(ctx, accessToken, projectID, resolveModelsListReadLimit(f.cfg))
	if err != nil {
		slog.Warn("antigravity quota summary unavailable", "error", err)
		return nil
	}
	now := time.Now()
	info := &UsageInfo{
		UpdatedAt:               &now,
		AntigravityQuota:        make(map[string]*AntigravityModelQuota),
		AntigravityQuotaDetails: make(map[string]*AntigravityModelDetail),
	}
	applyAntigravityQuotaSummary(info, summary)
	if len(info.AntigravityQuotaGroups) == 0 {
		return nil
	}
	tierRaw, tierNormalized, loadResp := f.fetchSubscriptionTier(ctx, client, accessToken)
	info.SubscriptionTier = tierNormalized
	info.SubscriptionTierRaw = tierRaw
	if loadResp != nil {
		for _, credit := range loadResp.GetAvailableCredits() {
			info.AICredits = append(info.AICredits, AICredit{
				CreditType:     credit.CreditType,
				Amount:         credit.GetAmount(),
				MinimumBalance: credit.GetMinimumAmount(),
			})
		}
	}
	return info
}

// fetchSubscriptionTier 获取账号订阅等级，失败返回空字符串。
// 同时返回 LoadCodeAssistResponse，以便提取 AI Credits 余额。
func (f *AntigravityQuotaFetcher) fetchSubscriptionTier(ctx context.Context, client *antigravity.Client, accessToken string) (raw, normalized string, loadResp *antigravity.LoadCodeAssistResponse) {
	loadResp, _, err := client.LoadCodeAssist(ctx, accessToken)
	if err != nil {
		slog.Warn("failed to fetch subscription tier", "error", err)
		return "", "", nil
	}
	if loadResp == nil {
		return "", "", nil
	}

	raw = loadResp.GetTier() // 已有方法：paidTier > currentTier
	normalized = normalizeTier(raw)
	return raw, normalized, loadResp
}

// normalizeTier 将原始 tier 字符串归一化为 FREE/PRO/ULTRA/UNKNOWN
func normalizeTier(raw string) string {
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(lower, "ultra"):
		return "ULTRA"
	case strings.Contains(lower, "pro"):
		return "PRO"
	case strings.Contains(lower, "free"):
		return "FREE"
	default:
		return "UNKNOWN"
	}
}

// buildUsageInfo 将 API 响应转换为 UsageInfo。
func (f *AntigravityQuotaFetcher) buildUsageInfo(modelsResp *antigravity.FetchAvailableModelsResponse, tierRaw, tierNormalized string, loadResp *antigravity.LoadCodeAssistResponse) *UsageInfo {
	now := time.Now()
	info := &UsageInfo{
		UpdatedAt:               &now,
		AntigravityQuota:        make(map[string]*AntigravityModelQuota),
		AntigravityQuotaDetails: make(map[string]*AntigravityModelDetail),
		SubscriptionTier:        tierNormalized,
		SubscriptionTierRaw:     tierRaw,
	}

	// 遍历所有模型，填充 AntigravityQuota 和 AntigravityQuotaDetails
	for modelName, modelInfo := range modelsResp.Models {
		if modelInfo.QuotaInfo == nil {
			continue
		}

		// remainingFraction 是剩余比例 (0.0-1.0)，转换为使用率百分比
		utilization := (1.0 - modelInfo.QuotaInfo.RemainingFraction) * 100

		info.AntigravityQuota[modelName] = &AntigravityModelQuota{
			Utilization: utilization,
			ResetTime:   modelInfo.QuotaInfo.ResetTime,
		}

		// 填充模型详细能力信息
		detail := &AntigravityModelDetail{
			DisplayName:        modelInfo.DisplayName,
			SupportsImages:     modelInfo.SupportsImages,
			SupportsThinking:   modelInfo.SupportsThinking,
			ThinkingBudget:     modelInfo.ThinkingBudget,
			Recommended:        modelInfo.Recommended,
			MaxTokens:          modelInfo.MaxTokens,
			MaxOutputTokens:    modelInfo.MaxOutputTokens,
			SupportedMimeTypes: modelInfo.SupportedMimeTypes,
		}
		info.AntigravityQuotaDetails[modelName] = detail
	}

	// 废弃模型转发规则
	if len(modelsResp.DeprecatedModelIDs) > 0 {
		info.ModelForwardingRules = make(map[string]string, len(modelsResp.DeprecatedModelIDs))
		for oldID, deprecated := range modelsResp.DeprecatedModelIDs {
			info.ModelForwardingRules[oldID] = deprecated.NewModelID
		}
	}

	// FiveHour 取剩余比例最低的配额组，不再依赖已下架的固定模型名单。
	info.AntigravityQuotaGroups = deriveAntigravityQuotaGroups(modelsResp.Models)
	fillFiveHourFromQuotaGroups(info)

	if loadResp != nil {
		for _, credit := range loadResp.GetAvailableCredits() {
			info.AICredits = append(info.AICredits, AICredit{
				CreditType:     credit.CreditType,
				Amount:         credit.GetAmount(),
				MinimumBalance: credit.GetMinimumAmount(),
			})
		}
	}

	return info
}

// GetProxyURL 获取账户的代理 URL
// GetProxyURL fail-closed：账号分配了代理但既没预加载、也无法从 proxyRepo 补齐时
// 返回错误，绝不回退直连（避免出口 IP 泄漏）。
func (f *AntigravityQuotaFetcher) GetProxyURL(ctx context.Context, account *Account) (string, error) {
	if account.ProxyID == nil {
		return "", nil
	}
	if account.Proxy != nil && account.Proxy.ID == *account.ProxyID {
		return account.Proxy.URL(), nil
	}
	if f.proxyRepo != nil {
		if proxy, err := f.proxyRepo.GetByID(ctx, *account.ProxyID); err == nil && proxy != nil {
			return proxy.URL(), nil
		}
	}
	return "", ErrAccountProxyUnavailable
}

// classifyForbiddenType 根据 403 响应体判断禁止类型
func classifyForbiddenType(body string) string {
	lower := strings.ToLower(body)
	switch {
	case strings.Contains(lower, "validation_required") ||
		strings.Contains(lower, "verify your account") ||
		strings.Contains(lower, "validation_url"):
		return forbiddenTypeValidation
	case strings.Contains(lower, "terms of service") ||
		strings.Contains(lower, "violation"):
		return forbiddenTypeViolation
	default:
		return forbiddenTypeForbidden
	}
}

// urlPattern 用于从 403 响应体中提取 URL（降级方案）
var urlPattern = regexp.MustCompile(`https://[^\s"'\\]+`)

// extractValidationURL 从 403 响应 JSON 中提取验证/申诉链接
func extractValidationURL(body string) string {
	// 1. 尝试结构化 JSON 提取: /error/details[*]/metadata/validation_url 或 appeal_url
	var parsed struct {
		Error struct {
			Details []struct {
				Metadata map[string]string `json:"metadata"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(body), &parsed) == nil {
		for _, detail := range parsed.Error.Details {
			if u := detail.Metadata["validation_url"]; u != "" {
				return u
			}
			if u := detail.Metadata["appeal_url"]; u != "" {
				return u
			}
		}
	}

	// 2. 降级：正则匹配 URL
	lower := strings.ToLower(body)
	if !strings.Contains(lower, "validation") &&
		!strings.Contains(lower, "verify") &&
		!strings.Contains(lower, "appeal") {
		return ""
	}
	// 先解码常见转义再匹配
	normalized := strings.ReplaceAll(body, `\u0026`, "&")
	if m := urlPattern.FindString(normalized); m != "" {
		return m
	}
	return ""
}

// resolveAntigravityQuotaBaseURLs 返回额度查询的端点顺序：账号的转发端点在前，
// 其余模型发现端点作为鉴权失败 / 空目录时的降级。
func resolveAntigravityQuotaBaseURLs(account *Account) ([]string, bool) {
	urls, fallbackOnAuthError := resolveAntigravityModelsBaseURLs(account)
	forward := resolveAntigravityForwardBaseURL(account)
	if forward == "" {
		return urls, fallbackOnAuthError
	}
	ordered := make([]string, 0, len(urls)+1)
	ordered = append(ordered, forward)
	for _, u := range urls {
		if u != forward {
			ordered = append(ordered, u)
		}
	}
	return ordered, fallbackOnAuthError
}

func isAntigravityQuotaAuthOrRateLimitError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "(HTTP 401)") || strings.Contains(msg, "(HTTP 429)")
}
