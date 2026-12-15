package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// AntigravityTextModel resolves the account alias and the requested reasoning
// tier before selecting a protocol. The caller has already applied channel mapping.
func AntigravityTextModel(ctx context.Context, account *Account, model string) string {
	if account == nil || account.Platform != PlatformAntigravity {
		return ""
	}
	model = strings.TrimPrefix(strings.TrimSpace(model), "models/")
	if mapped := resolveFinalAntigravityModelKey(ctx, account, model); mapped != "" {
		return mapped
	}
	// Keep the requested family for validation errors. Forwarding still
	// enforces the account's model restrictions.
	return model
}

// AntigravityTextProtocol classifies a final model ID without applying another
// mapping. Native OAuth carries either protocol over Google's v1internal API.
func AntigravityTextProtocol(mappedModel string) string {
	model := normalizeAntigravityModelName(mappedModel)
	switch {
	case strings.HasPrefix(model, "gemini-"):
		return PlatformGemini
	case strings.HasPrefix(model, "claude-"):
		return PlatformAnthropic
	default:
		return ""
	}
}

func isAntigravityGeminiRelay(ctx context.Context, account *Account, model string) bool {
	return account != nil && account.Platform == PlatformAntigravity &&
		(account.Type == AccountTypeUpstream || account.Type == AccountTypeAPIKey) &&
		AntigravityTextProtocol(AntigravityTextModel(ctx, account, model)) == PlatformGemini
}

// Gemini relays accept the public API, without the Google OAuth envelope.
// The same SSE processor handles both bare Gemini frames and v1internal frames.
func (s *AntigravityGatewayService) forwardGeminiRelay(ctx context.Context, c *gin.Context, account *Account, request antigravityCompatRequest) (*ForwardResult, error) {
	writeError := s.writeAntigravityCompatError
	if request.protocol == antigravityCompatMessages {
		writeError = s.writeClaudeError
	}
	if strings.TrimSpace(account.GetCredential("base_url")) == "" || strings.TrimSpace(account.GetCredential("api_key")) == "" {
		return nil, writeError(c, http.StatusBadGateway, "upstream_error", "Missing Gemini relay URL or API key")
	}
	intent := resolveGeminiThinkingIntent(request.reasoningEffort, request.thinking, request.outputConfig, request.originalModel)
	model := s.getMappedModelForThinkingLevel(account, request.originalModel, intent.Tier)
	if !isAntigravityGeminiModel(model) {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalFeatureGate)
		return nil, writeError(c, http.StatusForbidden, "permission_error", "Model is not available on this Gemini relay")
	}
	payload, err := s.buildGeminiCompatPayload(request.claudeBody, request.originalModel, model, intent, request.clientStream)
	if err != nil {
		return nil, writeError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	}
	ensureGeminiFunctionCallThoughtSignaturesInMap(payload)
	normalizeGeminiToolsForAIStudio(payload)
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, writeError(c, http.StatusBadRequest, "invalid_request_error", "Invalid Gemini request")
	}
	if geminiImageGenerationDenied(c, body, request.originalModel, model) {
		return nil, writeError(c, http.StatusBadRequest, "invalid_request_error", ImageGenerationPermissionMessage())
	}
	proxyURL, err := account.ProxyURLForOutbound()
	if err != nil {
		return nil, antigravityProxyUnavailableFailover(c, account, err, geminiTransportFailoverBody)
	}
	ctx, release := s.upstreamStreamContext(ctx, c)
	defer release()
	upstream, err := newGeminiAPIKeyRequest(ctx, account, model, "streamGenerateContent", true, body, s.validateRelayBaseURL)
	if err != nil {
		return nil, writeError(c, http.StatusBadGateway, "upstream_error", "Invalid Gemini relay configuration")
	}
	var resp *http.Response
	if profile := s.resolveTLSProfile(account); profile != nil {
		resp, err = s.httpUpstream.DoWithTLS(upstream, proxyURL, account.ID, account.Concurrency, profile)
	} else {
		resp, err = s.httpUpstream.Do(upstream, proxyURL, account.ID, account.Concurrency)
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &UpstreamFailoverError{StatusCode: http.StatusBadGateway, ResponseBody: geminiTransportFailoverBody}
	}
	return s.consumeAntigravityCompatResponse(ctx, c, account, &antigravityCompatUpstreamCall{
		request: request, billingModel: model, prefix: logPrefix(getSessionID(c), account.Name),
	}, resp)
}
