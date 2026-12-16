//go:build unit

package service

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAntigravityClaudeTierRouting(t *testing.T) {
	const opus = "claude-opus-5-5"
	const sonnet = "claude-sonnet-5-5"
	s := &AntigravityGatewayService{}
	ids := []string{opus + "-low", opus + "-medium", opus + "-high", sonnet + "-medium"}
	acc := newAntigravityAccountWithObservedCatalog(920001, ids)
	for _, tc := range []struct{ model, effort, want string }{
		{opus, "", opus + "-high"}, {opus, "low", opus + "-low"},
		{opus, "medium", opus + "-medium"}, {opus, "xhigh", opus + "-high"},
		{opus + "-low", "high", opus + "-low"}, {opus + "-max", "", opus + "-high"},
		{sonnet, "high", sonnet + "-medium"}, {sonnet, "none", sonnet + "-medium"},
		{"claude-opus-4-6", "low", "claude-opus-4-6-thinking"},
	} {
		require.Equal(t, tc.want, s.getMappedModelForThinkingLevel(acc, tc.model, tc.effort), tc.model+"/"+tc.effort)
	}
	require.Equal(t, opus+"-low", s.getMappedModelForThinkingLevel(newAntigravityAccountWithMapping(nil), opus, "low"))
	acc.Credentials[AntigravityModelRestrictionModeKey] = "whitelist"
	acc.Credentials["model_mapping"] = map[string]any{opus: opus}
	require.True(t, acc.IsModelSupported(opus+"-low"))
	require.Equal(t, opus+"-medium", s.getMappedModelForThinkingLevel(acc, opus, "medium"))
	require.Empty(t, s.getMappedModelForThinkingLevel(acc, sonnet, "low"))
	acc.Credentials["model_mapping"] = map[string]any{opus + "-low": opus + "-low"}
	require.True(t, acc.IsModelSupported(opus))
	require.True(t, explicitModelMappingClaims(*acc, opus))
	require.False(t, acc.IsModelSupported(opus+"-high"))
	require.Empty(t, s.getMappedModelForThinkingLevel(acc, opus+"-high", "low"))
	require.Equal(t, opus+"-low", s.getMappedModelForThinkingLevel(acc, opus, "high"))
	acc.Credentials["model_mapping"] = map[string]any{opus: opus + "-high"}
	require.Equal(t, opus+"-high", s.getMappedModelForThinkingLevel(acc, opus, "low"))
	acc.Credentials["model_mapping"] = map[string]any{"claude-*": "claude-sonnet-4-6"}
	require.Equal(t, "claude-sonnet-4-6", s.getMappedModelForThinkingLevel(acc, opus, "low"))
	acc.Credentials["model_mapping"] = map[string]any{"gemini-alias": opus}
	require.Equal(t, opus+"-high", s.getMappedModelForThinkingLevel(acc, "gemini-alias", ""))
	require.Equal(t, opus+"-low", s.getMappedModelForThinkingLevel(acc, "gemini-alias", "low"))
}

func TestAntigravityClaudeTierCatalog(t *testing.T) {
	const base = "claude-sonnet-5-5"
	ids := []string{base + "-high", base + "-medium", base + "-low", "claude-opus-4-6-thinking"}
	metadata := map[string]UpstreamModelMetadata{ids[0]: {ID: ids[0], DisplayName: "Claude Sonnet 5.5 (High)", ContextWindow: 200000}}
	folded, removed, meta := foldAntigravityGeminiTierModels(ids, metadata)
	require.Equal(t, []string{base, ids[3]}, folded)
	require.ElementsMatch(t, ids[:3], removed)
	require.Equal(t, "Claude Sonnet 5.5", meta[base].DisplayName)
	require.Equal(t, []string{"low", "medium", "high"}, meta[base].SupportedReasoningLevels)
	require.Equal(t, "high", meta[base].DefaultReasoningLevel)
	require.Equal(t, int64(200000), meta[base].ContextWindow)
	account := newAntigravityAccountWithObservedCatalog(920002, ids)
	models := []antigravity.ClaudeModel{{ID: ids[0]}, {ID: ids[2]}}
	projected := projectAntigravityAccountModels(models, account)
	require.Len(t, projected, 3)
	require.Equal(t, base, projected[0].ID)
	account.Credentials[AntigravityModelRestrictionModeKey] = "whitelist"
	account.Credentials["model_mapping"] = map[string]any{ids[2]: ids[2]}
	projected = projectAntigravityAccountModels(models, account)
	require.Len(t, projected, 2)
	require.Equal(t, base, projected[0].ID)
	require.Equal(t, ids[2], projected[1].ID)
	require.False(t, *upstreamModelMismatch(ids[2], base))
	require.True(t, *upstreamModelMismatch(ids[2], ids[0]))
}

func TestAntigravityClaudeRelayTierAcrossProtocols(t *testing.T) {
	for _, typ := range []string{AccountTypeAPIKey, AccountTypeUpstream} {
		for _, tc := range []struct{ path, body string }{
			{"/v1/messages", `{"model":"public-claude","thinking":{"type":"adaptive"},"output_config":{"effort":"low"},"max_tokens":100,"messages":[{"role":"user","content":"hello"}]}`},
			{"/v1/chat/completions", `{"model":"public-claude","messages":[{"role":"user","content":"hello"}],"reasoning_effort":"low"}`},
			{"/v1/responses", `{"model":"public-claude","input":"hello","reasoning":{"effort":"low"}}`},
		} {
			t.Run(typ+tc.path, func(t *testing.T) {
				acc := newAntigravityCompatAccount(typ)
				acc.Credentials = map[string]any{"base_url": "https://relay.example", "api_key": "relay-key", "model_mapping": map[string]any{"public-claude": "claude-opus-5-5"}}
				body := []byte(tc.body)
				c, rec := newAntigravityCompatContext(http.MethodPost, tc.path, body)
				reply := namespaceToolAnthropicStream()
				if tc.path == "/v1/messages" {
					reply = `{"id":"msg1","type":"message","role":"assistant","content":[{"type":"text","text":"hello"}],"usage":{"input_tokens":1,"output_tokens":1}}`
				}
				u := &anthropicHTTPUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply))}}
				g := &GatewayService{cfg: &config.Config{}, httpUpstream: u}
				var result *ForwardResult
				var err error
				switch tc.path {
				case "/v1/messages":
					if typ == AccountTypeUpstream {
						s := &AntigravityGatewayService{httpUpstream: u}
						result, err = s.Forward(t.Context(), c, acc, body, false)
					} else {
						p, e := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
						require.NoError(t, e)
						result, err = g.Forward(t.Context(), c, acc, p)
					}
				case "/v1/chat/completions":
					result, err = g.ForwardAsChatCompletions(t.Context(), c, acc, body, nil)
				default:
					result, err = g.ForwardAsResponses(t.Context(), c, acc, body, nil)
				}
				require.NoError(t, err, rec.Body.String())
				require.NotNil(t, u.lastReq)
				require.Equal(t, "relay.example", u.lastReq.URL.Host)
				path := "/v1/messages"
				if typ == AccountTypeAPIKey {
					path = "/antigravity" + path
				} else {
					require.Equal(t, "Bearer relay-key", getHeaderRaw(u.lastReq.Header, "authorization"))
				}
				require.Equal(t, path, u.lastReq.URL.Path)
				require.Equal(t, "relay-key", getHeaderRaw(u.lastReq.Header, "x-api-key"))
				require.Equal(t, "claude-opus-5-5-low", gjson.GetBytes(u.lastBody, "model").String())
				require.Equal(t, "claude-opus-5-5-low", result.UpstreamModel)
				require.NotNil(t, result.ReasoningEffort)
				require.Equal(t, "low", *result.ReasoningEffort)
			})
		}
	}
}

func TestAntigravityUnavailableWhitelistedTier(t *testing.T) {
	s := &AntigravityGatewayService{}
	for _, base := range []string{"claude-opus-5-5", "gemini-4-carbon"} {
		acc := newAntigravityAccountWithObservedCatalog(0, []string{base + "-high"})
		acc.Credentials[AntigravityModelRestrictionModeKey] = "whitelist"
		acc.Credentials["model_mapping"] = map[string]any{base + "-low": base + "-low"}
		for _, model := range []string{base, base + "-low", base + "-high"} {
			require.Empty(t, s.getMappedModelForThinkingLevel(acc, model, "high"), model)
		}
	}
}

func TestAntigravityClaudeCooldownUsesSelectedTier(t *testing.T) {
	const base = "claude-opus-5-5"
	acc := newAntigravityAccountWithObservedCatalog(920003, []string{base + "-low", base + "-high"})
	now := time.Now()
	setAccountModelRateLimitSnapshot(acc, base+"-high", now.Add(time.Hour), "test", now)
	require.True(t, acc.isModelRateLimitedWithContext(t.Context(), base))
	for _, tc := range []struct{ protocol, body string }{
		{"anthropic", `{"model":"claude-opus-5-5","output_config":{"effort":"low"}}`},
		{"anthropic", `{"model":"claude-opus-5-5","thinking":{"type":"enabled","budget_tokens":1024}}`},
		{"chat_completions", `{"model":"claude-opus-5-5","reasoning_effort":"low"}`},
		{"responses", `{"model":"claude-opus-5-5","reasoning":{"effort":"low"}}`},
	} {
		parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(tc.body)), tc.protocol)
		require.NoError(t, err)
		ctx := WithAntigravityRequestTier(t.Context(), parsed)
		require.Equal(t, base+"-low", resolveFinalAntigravityModelKey(ctx, acc, base), tc.body)
		require.Zero(t, acc.GetRateLimitRemainingTimeWithContext(ctx, base))
		require.True(t, acc.isModelRateLimitedWithContext(ctx, base+"-high"))
	}
	body := []byte(`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"LOW","includeThoughts":true}}}`)
	ctx := WithAntigravityNativeTier(t.Context(), body)
	require.False(t, acc.isModelRateLimitedWithContext(ctx, base))
	request, err := prepareGeminiRequestPayload(body, acc, "", true)
	require.NoError(t, err)
	applyAntigravityGeminiThinkingConfigToMap(request, base, base+"-low", geminiThinkingIntent{}, true)
	config := request["generationConfig"].(map[string]any)["thinkingConfig"].(map[string]any)
	require.Equal(t, map[string]any{"includeThoughts": true}, config)
}

func TestAntigravityClaudeTierAcrossProtocols(t *testing.T) {
	for _, tc := range []struct{ path, body, model string }{
		{"/v1/messages", `{"model":"claude-opus-5-5","thinking":{"type":"adaptive"},"output_config":{"effort":"low"},"messages":[{"role":"user","content":"hi"}]}`, "claude-opus-5-5-low"},
		{"/v1/chat/completions", `{"model":"claude-sonnet-5-5","reasoning_effort":"medium","messages":[{"role":"user","content":"hi"}]}`, "claude-sonnet-5-5-medium"},
		{"/v1/responses", `{"model":"claude-sonnet-5-5","reasoning":{"effort":"low"},"input":"hi"}`, "claude-sonnet-5-5-low"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{antigravityCompatSuccessResponse()}}
			s := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream)
			account := newAntigravityCompatAccount(AccountTypeOAuth)
			delete(account.Credentials, "model_mapping")
			body := []byte(tc.body)
			c, rec := newAntigravityCompatContext(http.MethodPost, tc.path, body)
			var result *ForwardResult
			var err error
			switch tc.path {
			case "/v1/messages":
				result, err = s.Forward(t.Context(), c, account, body, false)
			case "/v1/chat/completions":
				result, err = s.ForwardAsChatCompletions(t.Context(), c, account, body, nil)
			case "/v1/responses":
				result, err = s.ForwardAsResponses(t.Context(), c, account, body, nil)
			}
			require.NoError(t, err, rec.Body.String())
			require.Len(t, upstream.requestBodies, 1)
			wire := gjson.ParseBytes(upstream.requestBodies[0])
			require.Equal(t, tc.model, wire.Get("model").String())
			require.False(t, wire.Get("request.generationConfig.thinkingConfig.thinkingLevel").Exists())
			require.Equal(t, tc.model, result.UpstreamModel)
			variant, ok := antigravity.SplitThinkingVariant(tc.model)
			require.True(t, ok)
			require.Equal(t, &variant.Effort, result.ReasoningEffort)
			require.Equal(t, gjson.Get(tc.body, "model").String(), result.Model)
		})
	}
}
