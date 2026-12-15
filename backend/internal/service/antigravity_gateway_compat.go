package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type antigravityCompatProtocol uint8

const (
	antigravityCompatChatCompletions antigravityCompatProtocol = iota
	antigravityCompatResponses
	antigravityCompatMessages
)

const (
	// AntigravityCredentialRejectedClientMessage 是可安全返回给客户端的认证修复提示。
	AntigravityCredentialRejectedClientMessage = "Antigravity rejected the OAuth credential after refresh; reauthorize the account and verify project_id"
	// AntigravityCredentialRejectedReason 标识上游拒绝已刷新 OAuth 凭据。
	AntigravityCredentialRejectedReason GatewayFailureReason = "antigravity_oauth_credential_rejected"
)

const antigravityCompatMaxTokens = 64000

type antigravityCompatRequest struct {
	protocol        antigravityCompatProtocol
	originalBody    []byte
	claudeBody      []byte
	originalModel   string
	clientStream    bool
	includeUsage    bool
	startTime       time.Time
	reasoningEffort *string
	thinking        *antigravity.ThinkingConfig
	outputConfig    *antigravity.ClaudeOutputConfig
	metadata        json.RawMessage
}

type antigravityCompatUpstreamCall struct {
	request      antigravityCompatRequest
	billingModel string
	prefix       string
	proxyURL     string
	accessToken  string
	geminiBody   []byte
}

// ForwardAsChatCompletions 使用 Antigravity OAuth 或 Gemini 中转账号转发请求。
func (s *AntigravityGatewayService) ForwardAsChatCompletions(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	_ *ParsedRequest,
) (*ForwardResult, error) {
	if err := s.validateAntigravityCompatAccount(ctx, c, account, body); err != nil {
		return nil, err
	}

	var request apicompat.ChatCompletionsRequest
	if json.Unmarshal(body, &request) != nil {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
	}
	if strings.TrimSpace(request.Model) == "" {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", "model is required")
	}

	responsesRequest, err := chatCompletionsToResponses(settingServiceConfig(s.settingService), &request)
	if err != nil {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	}
	claudeRequest, err := convertAntigravityCompatResponsesToAnthropic(responsesRequest)
	if err != nil {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	}
	preserveChatCompletionTokenLimit(&request, claudeRequest)
	claudeRequest.Stream = request.Stream
	claudeBody, err := json.Marshal(claudeRequest)
	if err != nil {
		return nil, fmt.Errorf("marshal anthropic request: %w", err)
	}

	return s.forwardAntigravityCompat(ctx, c, account, antigravityCompatRequest{
		protocol:        antigravityCompatChatCompletions,
		thinking:        (*antigravity.ThinkingConfig)(claudeRequest.Thinking),
		outputConfig:    (*antigravity.ClaudeOutputConfig)(claudeRequest.OutputConfig),
		metadata:        claudeRequest.Metadata,
		originalBody:    body,
		claudeBody:      claudeBody,
		originalModel:   request.Model,
		clientStream:    request.Stream,
		includeUsage:    request.StreamOptions != nil && request.StreamOptions.IncludeUsage,
		startTime:       time.Now(),
		reasoningEffort: extractCCReasoningEffortFromBody(body),
	})
}

// ForwardAsResponses 使用 Antigravity OAuth 或 Gemini 中转账号转发请求。
func (s *AntigravityGatewayService) ForwardAsResponses(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	_ *ParsedRequest,
) (*ForwardResult, error) {
	if err := s.validateAntigravityCompatAccount(ctx, c, account, body); err != nil {
		return nil, err
	}

	var request apicompat.ResponsesRequest
	if json.Unmarshal(body, &request) != nil {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
	}
	if strings.TrimSpace(request.Model) == "" {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", "model is required")
	}

	claudeRequest, err := convertAntigravityCompatResponsesToAnthropic(&request)
	if err != nil {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	}
	claudeRequest.Stream = request.Stream
	claudeBody, err := json.Marshal(claudeRequest)
	if err != nil {
		return nil, fmt.Errorf("marshal anthropic request: %w", err)
	}

	return s.forwardAntigravityCompat(ctx, c, account, antigravityCompatRequest{
		protocol:        antigravityCompatResponses,
		thinking:        (*antigravity.ThinkingConfig)(claudeRequest.Thinking),
		outputConfig:    (*antigravity.ClaudeOutputConfig)(claudeRequest.OutputConfig),
		metadata:        claudeRequest.Metadata,
		originalBody:    body,
		claudeBody:      claudeBody,
		originalModel:   request.Model,
		clientStream:    request.Stream,
		startTime:       time.Now(),
		reasoningEffort: ExtractResponsesReasoningEffortFromBody(body),
	})
}

func (s *AntigravityGatewayService) validateAntigravityCompatAccount(ctx context.Context, c *gin.Context, account *Account, body []byte) error {
	if account != nil && account.Type != AccountTypeOAuth && strings.TrimSpace(account.GetCredential("base_url")) != "" &&
		isAntigravityGeminiRelay(ctx, account, gjson.GetBytes(body, "model").String()) {
		return nil
	}
	if account != nil && account.Platform == PlatformAntigravity && account.Type == AccountTypeOAuth {
		return nil
	}
	return s.writeAntigravityCompatError(
		c,
		http.StatusBadRequest,
		"invalid_request_error",
		"native OAuth account required for antigravity compatibility mode",
	)
}

func convertAntigravityCompatResponsesToAnthropic(request *apicompat.ResponsesRequest) (*apicompat.AnthropicRequest, error) {
	request.Instructions = antigravity.NeutralizeSystemIdentity(request.Instructions)
	neutralizeText := func(path string, text gjson.Result) error {
		if text.Type != gjson.String {
			return nil
		}
		neutral := antigravity.NeutralizeSystemIdentity(text.String())
		if neutral == text.String() {
			return nil
		}
		var err error
		request.Input, err = sjson.SetBytes(request.Input, path, neutral)
		return err
	}
	for itemIndex, item := range gjson.ParseBytes(request.Input).Array() {
		role := item.Get("role").String()
		if role != "system" && role != "developer" {
			continue
		}
		content := item.Get("content")
		path := fmt.Sprintf("%d.content", itemIndex)
		if content.Type == gjson.String {
			if err := neutralizeText(path, content); err != nil {
				return nil, err
			}
			continue
		}
		if !content.IsArray() {
			continue
		}
		for partIndex, part := range content.Array() {
			switch part.Get("type").String() {
			case "text", "input_text", "output_text":
				if err := neutralizeText(fmt.Sprintf("%s.%d.text", path, partIndex), part.Get("text")); err != nil {
					return nil, err
				}
			}
		}
	}
	return apicompat.ResponsesToAnthropicRequest(request)
}

func preserveChatCompletionTokenLimit(request *apicompat.ChatCompletionsRequest, claudeRequest *apicompat.AnthropicRequest) {
	if request == nil || claudeRequest == nil {
		return
	}
	limit := request.MaxTokens
	if request.MaxCompletionTokens != nil {
		limit = request.MaxCompletionTokens
	}
	if limit != nil && *limit > 0 {
		claudeRequest.MaxTokens = min(*limit, antigravityCompatMaxTokens)
	}
}

func (s *AntigravityGatewayService) forwardAntigravityCompat(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	request antigravityCompatRequest,
) (*ForwardResult, error) {
	result, err := s.forwardAntigravityCompatOnce(ctx, c, account, request)
	reportAntigravityForwardOutcome(ctx, account, result, err)
	return result, err
}

func (s *AntigravityGatewayService) forwardAntigravityCompatOnce(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	request antigravityCompatRequest,
) (*ForwardResult, error) {
	beginUpstreamResponseModelObservation(c)
	if account.Type != AccountTypeOAuth {
		return s.forwardGeminiRelay(ctx, c, account, request)
	}
	ctx = withAntigravityDevice(ctx, account)
	call, err := s.prepareAntigravityCompatCall(ctx, c, account, request)
	if err != nil {
		return nil, err
	}

	ctx, releaseUpstream := s.upstreamStreamContext(ctx, c)
	defer releaseUpstream()
	result, err := s.antigravityRetryLoop(antigravityRetryLoopParams{
		ctx:             ctx,
		prefix:          call.prefix,
		account:         account,
		proxyURL:        call.proxyURL,
		accessToken:     call.accessToken,
		action:          "streamGenerateContent",
		body:            call.geminiBody,
		c:               c,
		httpUpstream:    s.httpUpstream,
		settingService:  s.settingService,
		accountRepo:     s.accountRepo,
		handleError:     s.handleUpstreamError,
		requestedModel:  request.originalModel,
		isStickySession: false,
		groupID:         0,
		sessionHash:     "",
	})
	if err != nil {
		return nil, s.handleAntigravityCompatTransportError(c, err)
	}

	return s.consumeAntigravityCompatResponse(ctx, c, account, call, result.resp)
}

func (s *AntigravityGatewayService) prepareAntigravityCompatCall(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	request antigravityCompatRequest,
) (*antigravityCompatUpstreamCall, error) {
	thinkingIntent := resolveGeminiThinkingIntent(
		request.reasoningEffort,
		request.thinking,
		request.outputConfig,
		request.originalModel,
	)
	mappedModel := s.getMappedModelForThinkingLevel(
		account,
		request.originalModel,
		thinkingIntent.Tier,
	)
	if mappedModel == "" {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalFeatureGate)
		message := fmt.Sprintf("model %s not in whitelist", request.originalModel)
		return nil, s.writeAntigravityCompatError(c, http.StatusForbidden, "permission_error", message)
	}
	thinkingEnabled := request.thinking != nil &&
		(request.thinking.Type == "enabled" || request.thinking.Type == "adaptive")
	mappedModel = applyThinkingModelSuffix(mappedModel, thinkingEnabled)
	// The Gemini converter reads the message body itself. Only the Claude
	// transformer needs a second typed copy of the conversation.
	claudeRequest := antigravity.ClaudeRequest{Stream: request.clientStream}
	if isAntigravityGeminiModel(mappedModel) {
		if len(request.metadata) > 0 && json.Unmarshal(request.metadata, &claudeRequest.Metadata) != nil {
			return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", "Invalid metadata")
		}
	} else if json.Unmarshal(request.claudeBody, &claudeRequest) != nil {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", "Invalid request body")
	}
	if geminiImageGenerationDenied(c, nil, request.originalModel, mappedModel) {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", ImageGenerationPermissionMessage())
	}

	if s.tokenProvider == nil {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadGateway, "api_error", "Antigravity token provider not configured")
	}
	accessToken, err := s.tokenProvider.GetAccessToken(ctx, account)
	if err != nil {
		return nil, &UpstreamFailoverError{
			StatusCode:   http.StatusBadGateway,
			ResponseBody: []byte(`{"error":{"type":"authentication_error","message":"Failed to get upstream access token"},"type":"error"}`),
		}
	}

	projectID, err := resolveAntigravityProjectID(account)
	if err != nil {
		_ = s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, err
	}
	geminiBody, err := s.buildAntigravityCompatGeminiBodyForAccountWithThinking(
		ctx, c, account, request.claudeBody, &claudeRequest, projectID, request.originalModel, mappedModel, thinkingIntent,
	)
	if err != nil {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadRequest, "invalid_request_error", "Invalid request")
	}
	if rejected, rejectErr := s.rejectAntigravityCompatContextOverflow(c, account, geminiBody); rejected {
		return nil, rejectErr
	}

	request.reasoningEffort = ApplyThinkingEnabledFallback(request.reasoningEffort, request.originalBody, mappedModel)
	request.reasoningEffort = antigravityClaudeTierEffort(mappedModel, request.reasoningEffort)
	proxyURL, err := antigravityCompatProxyURL(account)
	if err != nil {
		return nil, antigravityProxyUnavailableFailover(c, account, err, gatewayTransportFailoverBody)
	}
	return &antigravityCompatUpstreamCall{
		request:      request,
		billingModel: mappedModel,
		prefix:       logPrefix(getSessionID(c), account.Name),
		proxyURL:     proxyURL,
		accessToken:  accessToken,
		geminiBody:   geminiBody,
	}, nil
}

func (s *AntigravityGatewayService) buildAntigravityCompatGeminiBody(
	ctx context.Context,
	claudeBody []byte,
	claudeRequest *antigravity.ClaudeRequest,
	projectID string,
	mappedModel string,
) ([]byte, error) {
	return s.buildAntigravityCompatGeminiBodyForAccount(ctx, nil, nil, claudeBody, claudeRequest, projectID, mappedModel)
}

func (s *AntigravityGatewayService) buildAntigravityCompatGeminiBodyForAccount(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	claudeBody []byte,
	claudeRequest *antigravity.ClaudeRequest,
	projectID string,
	mappedModel string,
) ([]byte, error) {
	originalModel := mappedModel
	var thinking *antigravity.ThinkingConfig
	var outputConfig *antigravity.ClaudeOutputConfig
	if claudeRequest != nil {
		if strings.TrimSpace(claudeRequest.Model) != "" {
			originalModel = claudeRequest.Model
		}
		thinking = claudeRequest.Thinking
		outputConfig = claudeRequest.OutputConfig
	}
	intent := resolveGeminiThinkingIntent(nil, thinking, outputConfig, originalModel)
	return s.buildAntigravityCompatGeminiBodyForAccountWithThinking(
		ctx, c, account, claudeBody, claudeRequest, projectID, originalModel, mappedModel, intent,
	)
}

func (s *AntigravityGatewayService) buildAntigravityCompatGeminiBodyForAccountWithThinking(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	claudeBody []byte,
	claudeRequest *antigravity.ClaudeRequest,
	projectID string,
	originalModel string,
	mappedModel string,
	thinkingIntent geminiThinkingIntent,
) ([]byte, error) {
	if isAntigravityGeminiModel(mappedModel) {
		reqMap, err := s.buildGeminiCompatPayload(claudeBody, originalModel, mappedModel, thinkingIntent, claudeRequest != nil && claudeRequest.Stream)
		if err != nil {
			return nil, err
		}
		rawSessionHint := extractDownstreamSessionHint(c)
		if claudeRequest != nil && claudeRequest.Metadata != nil && strings.TrimSpace(claudeRequest.Metadata.UserID) != "" {
			rawSessionHint = claudeRequest.Metadata.UserID
		}
		prepareGeminiRequestMap(reqMap, account, rawSessionHint, true)
		return marshalWrappedV1InternalRequest(projectID, mappedModel, account.AntigravityClientProfile(), reqMap)
	}

	options := s.getClaudeTransformOptionsForAccount(ctx, c, account)
	options.EnableIdentityPatch = true
	return antigravity.TransformClaudeToGeminiWithOptions(claudeRequest, projectID, mappedModel, options)
}

// Keep the converted prompt in memory through tool and thinking adaptation.
// Encoding then reparsing the full conversation here costs a round trip per turn.
func (s *AntigravityGatewayService) buildGeminiCompatPayload(body []byte, originalModel, mappedModel string, intent geminiThinkingIntent, stream bool) (map[string]any, error) {
	payload, err := convertClaudeMessagesToGeminiMap(body, mappedModel)
	if err != nil {
		return nil, err
	}
	if intent.Explicit || intent.FromModelSuffix || antigravity.IsGemini4Model(mappedModel) {
		applyAntigravityGeminiThinkingConfigToMap(payload, originalModel, mappedModel, intent, false)
	} else if stream && geminiThinkingParamForModel(mappedModel) != geminiThinkingParamNone {
		setGeminiThinkingConfigOnMap(payload, map[string]any{"includeThoughts": true})
	}
	if cfg := s.gatewayConfig(); cfg != nil && cfg.Gateway.AntigravityGeminiOmitIncludeThoughts {
		removeGeminiIncludeThoughtsFromMap(payload)
	}
	return payload, nil
}

// antigravityCompatProxyURL fail-closed：分配了代理但不可用时返回错误，绝不回退直连。
func antigravityCompatProxyURL(account *Account) (string, error) {
	return account.ProxyURLForOutbound()
}

func (s *AntigravityGatewayService) handleAntigravityCompatTransportError(c *gin.Context, err error) error {
	if switchErr, ok := IsAntigravityAccountSwitchError(err); ok {
		return switchErr.toFailoverError()
	}
	if c.Request.Context().Err() != nil {
		return s.writeAntigravityCompatError(c, antigravityStatusClientClosed, "client_disconnected", "Client disconnected before upstream response")
	}
	return s.writeAntigravityCompatError(c, http.StatusBadGateway, "upstream_error", "Upstream request failed after retries")
}

func (s *AntigravityGatewayService) consumeAntigravityCompatResponse(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	call *antigravityCompatUpstreamCall,
	resp *http.Response,
) (*ForwardResult, error) {
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, s.handleAntigravityCompatHTTPError(ctx, c, account, call, resp)
	}

	requestID := resp.Header.Get("x-request-id")
	if requestID != "" {
		c.Header("x-request-id", requestID)
	}
	streamResult, err := s.consumeAntigravityCompatSuccess(c, call, resp)
	if err != nil {
		partial := partialAntigravityUsageResult(c, resp, streamResult, call.request.originalModel, call.billingModel, call.request.clientStream, call.request.startTime, err)
		if partial != nil {
			partial.ReasoningEffort = call.request.reasoningEffort
		}
		return partial, err
	}
	if streamResult.usage == nil {
		streamResult.usage = &ClaudeUsage{}
	}

	return &ForwardResult{
		RequestID:                     requestID,
		UpstreamHeaders:               resp.Header,
		Usage:                         *streamResult.usage,
		UsageIncomplete:               streamResult.usageIncomplete,
		Model:                         call.request.originalModel,
		UpstreamModel:                 call.billingModel,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		Stream:                        call.request.clientStream,
		Duration:                      time.Since(call.request.startTime),
		FirstTokenMs:                  streamResult.firstTokenMs,
		ReasoningEffort:               call.request.reasoningEffort,
		ClientDisconnect:              streamResult.clientDisconnect,
	}, nil
}

func (s *AntigravityGatewayService) consumeAntigravityCompatSuccess(
	c *gin.Context,
	call *antigravityCompatUpstreamCall,
	resp *http.Response,
) (*antigravityStreamResult, error) {
	if call.request.protocol == antigravityCompatMessages {
		if call.request.clientStream {
			return s.handleClaudeStreamingResponse(c, resp, call.request.startTime, call.request.originalModel)
		}
		return s.handleClaudeStreamToNonStreaming(c, resp, call.request.startTime, call.request.originalModel)
	}
	if call.request.clientStream {
		if call.request.protocol == antigravityCompatChatCompletions {
			return s.handleChatCompletionsStreamingFromAntigravity(
				c,
				resp,
				call.request.startTime,
				call.request.originalModel,
				call.request.includeUsage,
			)
		}
		return s.handleResponsesStreamingFromAntigravity(c, resp, call.request.startTime, call.request.originalModel)
	}

	if call.request.protocol == antigravityCompatChatCompletions {
		return s.handleChatCompletionsNonStreamingFromAntigravity(c, resp, call.request.startTime, call.request.originalModel)
	}
	return s.handleResponsesNonStreamingFromAntigravity(c, resp, call.request.startTime, call.request.originalModel)
}

func (s *AntigravityGatewayService) handleAntigravityCompatHTTPError(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	call *antigravityCompatUpstreamCall,
	resp *http.Response,
) error {
	body := s.readUpstreamErrorBody(resp)
	s.handleUpstreamErrorAfterRetryLoop(
		ctx,
		c,
		call.prefix,
		account,
		resp.StatusCode,
		resp.Header,
		body,
		call.request.originalModel,
		0,
		"",
		false,
	)
	if s.shouldFailoverUpstreamError(resp.StatusCode) {
		message := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractAntigravityErrorMessage(body)))
		event := OpsUpstreamErrorEvent{
			ProxyID:            opsUpstreamProxyID(account),
			ProxyName:          opsUpstreamProxyName(account),
			Platform:           account.Platform,
			AccountID:          account.ID,
			AccountName:        account.Name,
			UpstreamStatusCode: resp.StatusCode,
			UpstreamRequestID:  resp.Header.Get("x-request-id"),
			Kind:               "failover",
			Message:            message,
			Detail:             s.getUpstreamErrorDetail(body),
		}
		if resp.StatusCode == http.StatusUnauthorized && account.Type == AccountTypeOAuth {
			event.Stage = string(GatewayFailureStageAccountAuth)
			event.Scope = string(GatewayFailureScopeAccount)
			event.Reason = string(AntigravityCredentialRejectedReason)
			appendOpsUpstreamError(c, event)
			return antigravityCredentialRejectedError(resp, body)
		}
		appendOpsUpstreamError(c, event)
		return &UpstreamFailoverError{
			StatusCode:      resp.StatusCode,
			ResponseBody:    body,
			ResponseHeaders: resp.Header.Clone(),
		}
	}
	if call.request.protocol == antigravityCompatMessages {
		return s.writeMappedClaudeError(c, account, resp.StatusCode, resp.Header.Get("x-request-id"), body)
	}
	return s.writeMappedAntigravityCompatError(c, account, resp.StatusCode, resp.Header.Get("x-request-id"), body)
}

func antigravityCredentialRejectedError(resp *http.Response, body []byte) *UpstreamFailoverError {
	return &UpstreamFailoverError{
		StatusCode:        resp.StatusCode,
		ResponseBody:      body,
		ResponseHeaders:   resp.Header.Clone(),
		Stage:             GatewayFailureStageAccountAuth,
		Scope:             GatewayFailureScopeAccount,
		Reason:            AntigravityCredentialRejectedReason,
		NextAccountAction: NextAccountRetry,
		ClientStatusCode:  http.StatusBadGateway,
		ClientMessage:     AntigravityCredentialRejectedClientMessage,
	}
}

func (s *AntigravityGatewayService) writeAntigravityCompatError(
	c *gin.Context,
	status int,
	errType string,
	message string,
) error {
	MarkResponseCommitted(c)
	c.JSON(status, gin.H{
		"error": gin.H{
			"message": message,
			"type":    errType,
			"param":   nil,
			"code":    nil,
		},
	})
	return errors.New(message)
}

func (s *AntigravityGatewayService) writeMappedAntigravityCompatError(
	c *gin.Context,
	account *Account,
	upstreamStatus int,
	upstreamRequestID string,
	body []byte,
) error {
	MarkResponseCommitted(c)
	message := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractAntigravityErrorMessage(body)))
	setOpsUpstreamError(c, upstreamStatus, message, s.getUpstreamErrorDetail(body))
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		UpstreamStatusCode: upstreamStatus,
		UpstreamRequestID:  upstreamRequestID,
		Kind:               "http_error",
		Message:            message,
	})
	c.JSON(mapUpstreamStatusCode(upstreamStatus), gin.H{
		"error": gin.H{
			"message": getPassthroughOrDefault(message, "Upstream request failed"),
			"type":    "upstream_error",
			"param":   nil,
			"code":    nil,
		},
	})
	return fmt.Errorf("upstream error: %d %s", upstreamStatus, message)
}

func (s *AntigravityGatewayService) handleChatCompletionsNonStreamingFromAntigravity(
	c *gin.Context,
	resp *http.Response,
	startTime time.Time,
	originalModel string,
) (*antigravityStreamResult, error) {
	claudeResponse, thoughtsTokens, result, err := s.collectClaudeStreamResponseWithThoughts(c, resp, startTime, originalModel)
	if err != nil {
		return result, s.mapAntigravityCompatCollectionError(c, err)
	}
	var anthropicResponse apicompat.AnthropicResponse
	if json.Unmarshal(claudeResponse, &anthropicResponse) != nil {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadGateway, "upstream_error", "Failed to parse upstream response")
	}
	if thoughtsTokens > 0 {
		anthropicResponse.Usage.OutputTokensDetails = &apicompat.AnthropicOutputTokensDetails{ThinkingTokens: thoughtsTokens}
	}
	responsesResponse := apicompat.AnthropicToResponsesResponse(&anthropicResponse)
	c.JSON(http.StatusOK, apicompat.ResponsesToChatCompletions(responsesResponse, originalModel))
	return result, nil
}

func (s *AntigravityGatewayService) handleResponsesNonStreamingFromAntigravity(
	c *gin.Context,
	resp *http.Response,
	startTime time.Time,
	originalModel string,
) (*antigravityStreamResult, error) {
	claudeResponse, thoughtsTokens, result, err := s.collectClaudeStreamResponseWithThoughts(c, resp, startTime, originalModel)
	if err != nil {
		return result, s.mapAntigravityCompatCollectionError(c, err)
	}
	var anthropicResponse apicompat.AnthropicResponse
	if json.Unmarshal(claudeResponse, &anthropicResponse) != nil {
		return nil, s.writeAntigravityCompatError(c, http.StatusBadGateway, "upstream_error", "Failed to parse upstream response")
	}
	if thoughtsTokens > 0 {
		anthropicResponse.Usage.OutputTokensDetails = &apicompat.AnthropicOutputTokensDetails{ThinkingTokens: thoughtsTokens}
	}
	c.JSON(http.StatusOK, apicompat.AnthropicToResponsesResponse(&anthropicResponse))
	return result, nil
}

func (s *AntigravityGatewayService) mapAntigravityCompatCollectionError(c *gin.Context, err error) error {
	var failoverError *UpstreamFailoverError
	if errors.As(err, &failoverError) {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, antigravity.ErrMalformedFunctionCall) {
		return s.writeAntigravityCompatError(c, http.StatusBadGateway, "malformed_function_call", err.Error())
	}
	if strings.Contains(err.Error(), "stream data interval timeout") {
		return s.writeAntigravityCompatError(c, http.StatusBadGateway, "upstream_timeout", "Upstream stream data interval timeout")
	}
	if errors.Is(err, bufio.ErrTooLong) {
		return s.writeAntigravityCompatError(c, http.StatusBadGateway, "response_too_large", "Upstream response line too long")
	}
	return s.writeAntigravityCompatError(c, http.StatusBadGateway, "upstream_error", "Failed to parse upstream response")
}

// removeGeminiIncludeThoughtsFromMap 删除 generationConfig.thinkingConfig.includeThoughts，
// 让上游按模型默认决定是否返回思考摘要；thinkingConfig 因此变空时一并删除。
func removeGeminiIncludeThoughtsFromMap(reqMap map[string]any) {
	genCfg, ok := reqMap["generationConfig"].(map[string]any)
	if !ok {
		return
	}
	thinkingCfg, ok := genCfg["thinkingConfig"].(map[string]any)
	if !ok {
		return
	}
	delete(thinkingCfg, "includeThoughts")
	if len(thinkingCfg) == 0 {
		delete(genCfg, "thinkingConfig")
	}
}
