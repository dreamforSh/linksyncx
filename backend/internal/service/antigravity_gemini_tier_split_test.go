//go:build unit

package service

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 2026-12 Antigravity 上游真实目录（管理后台截图）：模型名里编码了思考档位。
var antigravityGemini4TierCatalog = []string{
	"gemini-4-carbon-high",
	"gemini-4-carbon-low",
	"gemini-4-carbon-medium",
	"gemini-4-hydrogen-high",
	"gemini-4-hydrogen-low",
	"gemini-4-hydrogen-medium",
	"gemini-4-hydrogen-sonar",
	"gemini-4-hydrogen-tiered-high",
	"gemini-4-hydrogen-tiered-xhigh",
	"gemini-4-hydrogen-xhigh",
	"gemini-4-neon-high",
	"gemini-4-neon-low",
	"gemini-4-neon-medium",
	"gemini-4-neon-xhigh",
}

func newAntigravityAccountWithObservedCatalog(id int64, models []string) *Account {
	catalog := make(map[string]any, len(models))
	for _, m := range models {
		catalog[m] = map[string]any{"display_name": m}
	}
	return &Account{
		ID:          id,
		Name:        "ag-tier",
		Platform:    PlatformAntigravity,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{},
		Extra: map[string]any{
			"antigravity_model_catalog": map[string]any{
				"source":    "upstream",
				"synced_at": "2026-12-03T00:00:00Z",
				"models":    catalog,
			},
		},
	}
}

func TestAntigravityGemini4TierSplit_OpenAIEffortSelectsVariant(t *testing.T) {
	account := newAntigravityAccountWithObservedCatalog(9_100_001, antigravityGemini4TierCatalog)
	svc := &AntigravityGatewayService{}

	tests := []struct {
		model     string
		effort    string
		wantModel string
		wantLevel string
	}{
		// xhigh / max 不再被压成 high：命中真实的 -xhigh 变体，上游 thinkingLevel 仍为 high。
		{"gemini-4-neon", "xhigh", "gemini-4-neon-xhigh", "high"},
		{"gemini-4-neon", "max", "gemini-4-neon-xhigh", "high"},
		{"gemini-4-hydrogen", "xhigh", "gemini-4-hydrogen-xhigh", "high"},
		{"gemini-4-neon", "high", "gemini-4-neon-high", "high"},
		{"gemini-4-neon", "medium", "gemini-4-neon-medium", "medium"},
		{"gemini-4-neon", "low", "gemini-4-neon-low", "low"},
		// 缺档就近回退：carbon 没有 xhigh → high；没有 minimal → low（而不是跳到 high）。
		{"gemini-4-carbon", "xhigh", "gemini-4-carbon-high", "high"},
		{"gemini-4-carbon", "minimal", "gemini-4-carbon-low", "minimal"},
		{"gemini-4-carbon", "none", "gemini-4-carbon-low", "minimal"},
		// tiered 族只有 high / xhigh。
		{"gemini-4-hydrogen-tiered", "medium", "gemini-4-hydrogen-tiered-high", "medium"},
		{"gemini-4-hydrogen-tiered", "xhigh", "gemini-4-hydrogen-tiered-xhigh", "high"},
		{"gemini-4-hydrogen-tiered", "low", "gemini-4-hydrogen-tiered-high", "low"},
		// 未指定档位默认 high。
		{"gemini-4-neon", "", "gemini-4-neon-high", "high"},
		// 非档位后缀的独立模型原样转发。
		{"gemini-4-hydrogen-sonar", "low", "gemini-4-hydrogen-sonar", "low"},
	}
	for _, tt := range tests {
		t.Run(tt.model+"/"+tt.effort, func(t *testing.T) {
			var effort *string
			if tt.effort != "" {
				e := tt.effort
				effort = &e
			}
			intent := resolveGeminiThinkingIntent(effort, nil, nil, tt.model)
			require.Equal(t, tt.wantLevel, intent.Level)
			require.Equal(t, tt.wantModel, svc.getMappedModelForThinkingLevel(account, tt.model, intent.Tier))
		})
	}
}

func TestAntigravityGemini4TierSplit_SuffixedRequestFallsBackToNearestVariant(t *testing.T) {
	account := newAntigravityAccountWithObservedCatalog(9_100_002, antigravityGemini4TierCatalog)
	svc := &AntigravityGatewayService{}

	// 客户端直接写了上游不存在的档位后缀：按就近档位落到真实变体，而不是 404。
	intent := resolveGeminiThinkingIntent(nil, nil, nil, "gemini-4-neon-max")
	require.Equal(t, "max", intent.Tier)
	require.Equal(t, "high", intent.Level)
	require.Equal(t, "gemini-4-neon-xhigh", svc.getMappedModelForThinkingLevel(account, "gemini-4-neon-max", intent.Tier))

	intent = resolveGeminiThinkingIntent(nil, nil, nil, "gemini-4-carbon-minimal")
	require.Equal(t, "gemini-4-carbon-low", svc.getMappedModelForThinkingLevel(account, "gemini-4-carbon-minimal", intent.Tier))

	// 上游真实存在的变体保持不变。
	intent = resolveGeminiThinkingIntent(nil, nil, nil, "gemini-4-hydrogen-tiered-xhigh")
	require.Equal(t, "gemini-4-hydrogen-tiered-xhigh", svc.getMappedModelForThinkingLevel(account, "gemini-4-hydrogen-tiered-xhigh", intent.Tier))
}

func TestAntigravityGemini4TierSplit_ClaudeOutputEffortAndNativeBody(t *testing.T) {
	account := newAntigravityAccountWithObservedCatalog(9_100_003, antigravityGemini4TierCatalog)
	svc := &AntigravityGatewayService{}

	intent := resolveGeminiThinkingIntent(nil, nil, &antigravity.ClaudeOutputConfig{Effort: "xhigh"}, "gemini-4-neon")
	require.Equal(t, "gemini-4-neon-xhigh", svc.getMappedModelForThinkingLevel(account, "gemini-4-neon", intent.Tier))

	body := []byte(`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"xhigh"}}}`)
	require.Equal(t, "xhigh", geminiThinkingLevelFromBody(body))
	require.Equal(t, "gemini-4-neon-xhigh", svc.getMappedModelForThinkingLevel(account, "gemini-4-neon", geminiThinkingLevelFromBody(body)))
}

func TestAntigravityGemini4TierSplit_ModelListExposesBareModels(t *testing.T) {
	account := newAntigravityAccountWithObservedCatalog(9_100_004, antigravityGemini4TierCatalog)
	upstream := make([]antigravity.ClaudeModel, 0, len(antigravityGemini4TierCatalog))
	for _, id := range antigravityGemini4TierCatalog {
		upstream = append(upstream, antigravity.ClaudeModel{ID: id, Type: "model", DisplayName: id})
	}
	ids := make(map[string]struct{})
	for _, m := range projectAntigravityAccountModels(upstream, account) {
		ids[m.ID] = struct{}{}
	}
	for _, want := range []string{
		"gemini-4-carbon",
		"gemini-4-hydrogen",
		"gemini-4-hydrogen-tiered",
		"gemini-4-hydrogen-sonar",
		"gemini-4-neon",
		"gemini-4-neon-xhigh",
	} {
		require.Contains(t, ids, want)
	}
}

func TestAntigravityGemini4TierSplit_CodexReasoningLevelsFollowVariants(t *testing.T) {
	available := make(map[string]struct{})
	for _, id := range antigravityGemini4TierCatalog {
		available[id] = struct{}{}
	}
	efforts := func(model string) ([]string, string) {
		levels, def, ok := geminiVariantCodexReasoningLevels(model, available)
		require.True(t, ok, model)
		out := make([]string, 0, len(levels))
		for _, l := range levels {
			out = append(out, l.Effort)
		}
		return out, def
	}

	got, def := efforts("gemini-4-neon")
	require.Equal(t, []string{"low", "medium", "high", "xhigh"}, got)
	require.Equal(t, "high", def)

	got, def = efforts("gemini-4-carbon")
	require.Equal(t, []string{"low", "medium", "high"}, got)
	require.Equal(t, "high", def)

	got, def = efforts("gemini-4-hydrogen-tiered")
	require.Equal(t, []string{"high", "xhigh"}, got)
	require.Equal(t, "high", def)

	_, _, ok := geminiVariantCodexReasoningLevels("gemini-4-neon-xhigh", available)
	require.False(t, ok, "variant IDs keep their static reasoning levels")
	_, _, ok = geminiVariantCodexReasoningLevels("gemini-4-hydrogen-sonar", available)
	require.False(t, ok)
}

// Gemini 4 的流式响应：思考 + 正文 + 工具调用 + usage（含 thoughtsTokenCount / 缓存命中）。
func antigravityGemini4ThinkingToolStream() string {
	lines := []string{
		`{"response":{"responseId":"r1","modelVersion":"gemini-4-neon-xhigh","candidates":[{"content":{"role":"model","parts":[{"text":"Let me think.","thought":true}]}}]}}`,
		`{"response":{"responseId":"r1","modelVersion":"gemini-4-neon-xhigh","candidates":[{"content":{"role":"model","parts":[{"text":" More.","thought":true,"thoughtSignature":"c2lnLTE="}]}}]}}`,
		`{"response":{"responseId":"r1","modelVersion":"gemini-4-neon-xhigh","candidates":[{"content":{"role":"model","parts":[{"text":"Hello"}]}}]}}`,
		`{"response":{"responseId":"r1","modelVersion":"gemini-4-neon-xhigh","candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Tokyo"}},"thoughtSignature":"c2lnLTI="}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":20,"thoughtsTokenCount":50,"cachedContentTokenCount":40,"totalTokenCount":170}}}`,
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("data: " + l + "\n\n")
	}
	return b.String()
}

func newAntigravityGemini4StreamResponse() *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(antigravityGemini4ThinkingToolStream())),
	}
}

func TestAntigravityGemini4CompatStreamReportsReasoning(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("chat stream", func(t *testing.T) {
		svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)
		c, rec := newAntigravityCompatContext(http.MethodPost, "/antigravity/v1/chat/completions", nil)
		result, err := svc.handleChatCompletionsStreamingFromAntigravity(c, newAntigravityGemini4StreamResponse(), time.Now(), "gemini-4-neon", true)
		require.NoError(t, err)
		require.Equal(t, 70, result.usage.OutputTokens, "thinking tokens stay in the billed output total")
		body := rec.Body.String()
		require.Contains(t, body, `"reasoning_content":"Let me think."`)
		require.Contains(t, body, `"model":"gemini-4-neon"`)
		require.Contains(t, body, `"completion_tokens_details":{"reasoning_tokens":50}`)
		require.Contains(t, body, `"prompt_tokens_details":{"cached_tokens":40}`)
		require.Contains(t, body, `"finish_reason":"tool_calls"`)
		require.Equal(t, 1, strings.Count(body, "data: [DONE]"))
		require.NotContains(t, body, "reasoning_summary_part", "chat stream must not leak Responses lifecycle events")
	})

	t.Run("responses stream", func(t *testing.T) {
		svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)
		c, rec := newAntigravityCompatContext(http.MethodPost, "/antigravity/v1/responses", nil)
		_, err := svc.handleResponsesStreamingFromAntigravity(c, newAntigravityGemini4StreamResponse(), time.Now(), "gemini-4-neon")
		require.NoError(t, err)
		body := rec.Body.String()
		added := strings.Index(body, "event: response.reasoning_summary_part.added")
		firstDelta := strings.Index(body, "event: response.reasoning_summary_text.delta")
		require.True(t, added >= 0 && added < firstDelta, "summary_part.added must precede the first reasoning delta")
		require.Contains(t, body, `"text":"Let me think. More.","type":"response.reasoning_summary_text.done"`)
		require.Contains(t, body, "event: response.reasoning_summary_part.done")
		require.Contains(t, body, `"output_tokens_details":{"reasoning_tokens":50}`)
	})

	t.Run("non-stream", func(t *testing.T) {
		svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)
		c, rec := newAntigravityCompatContext(http.MethodPost, "/antigravity/v1/chat/completions", nil)
		_, err := svc.handleChatCompletionsNonStreamingFromAntigravity(c, newAntigravityGemini4StreamResponse(), time.Now(), "gemini-4-neon")
		require.NoError(t, err)
		require.Contains(t, rec.Body.String(), `"completion_tokens_details":{"reasoning_tokens":50}`)

		c, rec = newAntigravityCompatContext(http.MethodPost, "/antigravity/v1/responses", nil)
		_, err = svc.handleResponsesNonStreamingFromAntigravity(c, newAntigravityGemini4StreamResponse(), time.Now(), "gemini-4-neon")
		require.NoError(t, err)
		require.Contains(t, rec.Body.String(), `"output_tokens_details":{"reasoning_tokens":50}`)
	})
}

func TestGemini4NeonAndTieredVariantsAreBillable(t *testing.T) {
	svc := NewBillingService(&config.Config{}, nil)
	tokens := UsageTokens{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheReadTokens: 1_000_000}
	for _, tc := range []struct {
		model               string
		tier                string
		input, output, read float64
	}{
		{"gemini-4-neon", "", 3, 15, 0.15},
		{"gemini-4-neon-xhigh", "", 3, 15, 0.15},
		{"gemini-4-neon-low", "", 3, 15, 0.15},
		{"gemini-4-neon", "priority", 5.4, 27, 0.27},
		{"gemini-4-hydrogen-tiered-xhigh", "", 1.5, 7.5, 0.075},
		{"gemini-4-hydrogen-sonar", "", 1.5, 7.5, 0.075},
	} {
		t.Run(tc.model+"/"+tc.tier, func(t *testing.T) {
			cost, err := svc.CalculateCostWithServiceTier(tc.model, tokens, 1, tc.tier)
			require.NoError(t, err)
			require.InDelta(t, tc.input, cost.InputCost, 1e-9)
			require.InDelta(t, tc.output, cost.OutputCost, 1e-9)
			require.InDelta(t, tc.read, cost.CacheReadCost, 1e-9)
		})
	}
	require.Equal(t, "gemini-4-hydrogen", normalizeGeminiThinkingTierAlias("gemini-4-hydrogen-tiered-xhigh"))
	require.Equal(t, "gemini-4-neon", normalizeGeminiThinkingTierAlias("gemini-4-neon-xhigh"))
	require.Zero(t, builtinGeminiCacheStoragePrice("gemini-4-neon"))
}

func TestDefaultPricingIncludesGemini4NeonRates(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "resources", "model-pricing", "model_prices_and_context_window.json"))
	require.NoError(t, err)
	pricingSvc := &PricingService{}
	pricingData, err := pricingSvc.parsePricingData(data)
	require.NoError(t, err)
	pricingSvc.pricingData = pricingData

	for _, model := range []string{"gemini-4-neon", "gemini-4-neon-xhigh"} {
		pricing := pricingSvc.GetModelPricing(model)
		require.NotNil(t, pricing, model)
		require.InDelta(t, 3e-6, pricing.InputCostPerToken, 1e-15)
		require.InDelta(t, 15e-6, pricing.OutputCostPerToken, 1e-15)
		require.InDelta(t, 0.15e-6, pricing.CacheReadInputTokenCost, 1e-15)
		require.InDelta(t, 5.4e-6, pricing.InputCostPerTokenPriority, 1e-15)
		require.InDelta(t, 27e-6, pricing.OutputCostPerTokenPriority, 1e-15)
		require.InDelta(t, 0.27e-6, pricing.CacheReadInputTokenCostPriority, 1e-15)
	}
}

func TestAntigravityV1InternalWireWrapsResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)

	c, rec := newAntigravityCompatContext(http.MethodPost, "/v1internal:streamGenerateContent", nil)
	MarkAntigravityV1InternalWire(c)
	_, err := svc.handleGeminiStreamingResponse(c, newAntigravityGemini4StreamResponse(), time.Now())
	require.NoError(t, err)
	frames := 0
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		frames++
		payload := strings.TrimPrefix(line, "data: ")
		require.True(t, strings.HasPrefix(payload, `{"response":{`), payload)
		require.NotContains(t, payload, "traceId")
	}
	require.Equal(t, 4, frames)

	c, rec = newAntigravityCompatContext(http.MethodPost, "/v1internal:generateContent", nil)
	MarkAntigravityV1InternalWire(c)
	_, err = svc.handleGeminiStreamToNonStreaming(c, newAntigravityGemini4StreamResponse(), time.Now())
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(rec.Body.String(), `{"response":{`), rec.Body.String())
	require.Contains(t, rec.Body.String(), `"thoughtsTokenCount":50`)

	// 未标记时保持 /v1beta 的解包格式。
	c, rec = newAntigravityCompatContext(http.MethodPost, "/antigravity/v1beta/models/gemini-4-neon:streamGenerateContent", nil)
	_, err = svc.handleGeminiStreamingResponse(c, newAntigravityGemini4StreamResponse(), time.Now())
	require.NoError(t, err)
	require.NotContains(t, rec.Body.String(), `{"response":`)
}

func TestAntigravityGemini4TierSplit_SyncFoldsTiersToBareModels(t *testing.T) {
	metadata := map[string]UpstreamModelMetadata{
		"gemini-4-neon-high": {ID: "gemini-4-neon-high", DisplayName: "Gemini 4 Neon (High)", ContextWindow: 1_048_576},
	}
	svc := &AccountTestService{}
	catalog, err := svc.syncAntigravityModelCatalog(
		t.Context(),
		&Account{Platform: PlatformAntigravity, Type: AccountTypeOAuth, Credentials: map[string]any{}},
		antigravityGemini4TierCatalog, nil, time.Now(),
	)
	require.NoError(t, err)
	require.Equal(t, []string{
		"gemini-4-carbon",
		"gemini-4-hydrogen",
		"gemini-4-hydrogen-sonar",
		"gemini-4-hydrogen-tiered",
		"gemini-4-neon",
	}, catalog.Models)
	require.Len(t, catalog.SupersededModels, len(antigravityGemini4TierCatalog)-1)
	require.NotContains(t, catalog.SupersededModels, "gemini-4-hydrogen-sonar")

	_, _, folded := foldAntigravityGeminiTierModels(antigravityGemini4TierCatalog, metadata)
	neon, ok := folded["gemini-4-neon"]
	require.True(t, ok)
	require.Equal(t, "gemini-4-neon", neon.ID)
	require.Equal(t, int64(1_048_576), neon.ContextWindow)
	require.Equal(t, []string{"low", "medium", "high", "xhigh"}, neon.SupportedReasoningLevels)
	require.Equal(t, "high", neon.DefaultReasoningLevel)
	require.NotContains(t, strings.ToLower(neon.DisplayName), "high")
}

func TestAntigravityGemini4TierSplit_BareWhitelistServesTiers(t *testing.T) {
	account := newAntigravityAccountWithObservedCatalog(9_100_020, antigravityGemini4TierCatalog)
	account.Credentials[AntigravityModelRestrictionModeKey] = "whitelist"
	account.Credentials["model_mapping"] = map[string]any{
		"gemini-4-carbon":          "gemini-4-carbon",
		"gemini-4-hydrogen":        "gemini-4-hydrogen",
		"gemini-4-hydrogen-sonar":  "gemini-4-hydrogen-sonar",
		"gemini-4-hydrogen-tiered": "gemini-4-hydrogen-tiered",
		"gemini-4-neon":            "gemini-4-neon",
	}
	svc := &AntigravityGatewayService{}

	for _, model := range []string{"gemini-4-hydrogen", "gemini-4-hydrogen-xhigh", "gemini-4-carbon-xhigh", "gemini-4-hydrogen-tiered-xhigh", "gemini-4-hydrogen-sonar"} {
		require.True(t, account.IsModelSupported(model), model)
	}
	require.False(t, account.IsModelSupported("gemini-4-argon-high"))

	tests := []struct {
		model, tier, want string
	}{
		{"gemini-4-hydrogen", "xhigh", "gemini-4-hydrogen-xhigh"},
		{"gemini-4-hydrogen", "low", "gemini-4-hydrogen-low"},
		{"gemini-4-carbon", "xhigh", "gemini-4-carbon-high"},
		{"gemini-4-neon", "", "gemini-4-neon-high"},
		{"gemini-4-hydrogen-tiered", "xhigh", "gemini-4-hydrogen-tiered-xhigh"},
		{"gemini-4-hydrogen-xhigh", "xhigh", "gemini-4-hydrogen-xhigh"},
		{"gemini-4-carbon-xhigh", "xhigh", "gemini-4-carbon-high"},
		{"gemini-4-hydrogen-sonar", "high", "gemini-4-hydrogen-sonar"},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, svc.getMappedModelForThinkingLevel(account, tt.model, tt.tier), tt.model+"/"+tt.tier)
	}
}

func TestAntigravityGemini4TierSplit_TierEchoIsNotModelMismatch(t *testing.T) {
	cases := []struct {
		sent, response string
		mismatch       bool
	}{
		{"gemini-4-hydrogen-xhigh", "gemini-4-hydrogen", false},
		{"gemini-4-neon-low", "models/gemini-4-neon", false},
		{"gemini-4-hydrogen-tiered-xhigh", "gemini-4-hydrogen", false},
		{"gemini-4-hydrogen-tiered-xhigh", "gemini-4-hydrogen-tiered", false},
		{"gemini-4-neon-high", "gemini-4-carbon", true},
		{"gemini-4-hydrogen-sonar", "gemini-4-hydrogen", true},
	}
	for _, tc := range cases {
		got := upstreamModelMismatch(tc.sent, tc.response)
		require.NotNil(t, got)
		require.Equal(t, tc.mismatch, *got, tc.sent+" vs "+tc.response)
	}
}

func TestAntigravityGemini4TierSplit_TierOnlyWhitelistServesBareModel(t *testing.T) {
	// 白名单还是旧目录（只有带档位的变体），客户端按新模型列表请求裸模型名。
	account := newAntigravityAccountWithObservedCatalog(9_100_021, antigravityGemini4TierCatalog)
	account.Credentials[AntigravityModelRestrictionModeKey] = "whitelist"
	raw := map[string]any{}
	for _, id := range antigravityGemini4TierCatalog {
		raw[id] = id
	}
	account.Credentials["model_mapping"] = raw
	svc := &AntigravityGatewayService{}

	for _, model := range []string{"gemini-4-carbon", "gemini-4-hydrogen", "gemini-4-neon", "gemini-4-hydrogen-tiered"} {
		require.True(t, account.IsModelSupported(model), model)
		require.NotEmpty(t, mapAntigravityModel(account, model), model)
	}
	require.False(t, account.IsModelSupported("gemini-4-argon"))
	require.Empty(t, mapAntigravityModel(account, "gemini-4-argon"))

	for _, tt := range []struct{ model, tier, want string }{
		{"gemini-4-carbon", "", "gemini-4-carbon-high"},
		{"gemini-4-carbon", "low", "gemini-4-carbon-low"},
		{"gemini-4-carbon", "xhigh", "gemini-4-carbon-high"},
		{"gemini-4-neon", "xhigh", "gemini-4-neon-xhigh"},
		{"gemini-4-hydrogen-tiered", "xhigh", "gemini-4-hydrogen-tiered-xhigh"},
	} {
		require.Equal(t, tt.want, svc.getMappedModelForThinkingLevel(account, tt.model, tt.tier), tt.model+"/"+tt.tier)
	}

	// 白名单里没有的档位变体不能靠裸名兜底放行到上游不存在的 ID。
	narrow := newAntigravityAccountWithObservedCatalog(9_100_022, antigravityGemini4TierCatalog)
	narrow.Credentials[AntigravityModelRestrictionModeKey] = "whitelist"
	narrow.Credentials["model_mapping"] = map[string]any{"gemini-4-carbon-low": "gemini-4-carbon-low"}
	require.Equal(t, "gemini-4-carbon-low", svc.getMappedModelForThinkingLevel(narrow, "gemini-4-carbon", "xhigh"))
	require.False(t, narrow.IsModelSupported("gemini-4-neon"))
}
