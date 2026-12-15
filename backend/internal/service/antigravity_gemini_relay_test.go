//go:build unit

package service

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAntigravityGeminiRelayRoutesByMappedModel(t *testing.T) {
	for _, typ := range []string{AccountTypeAPIKey, AccountTypeUpstream} {
		for _, tc := range []struct{ path, body, marker string }{
			{"/v1/messages", `{"model":"gemini-4-carbon","output_config":{"effort":"low"},"stream":true,"messages":[{"role":"user","content":"hi"}]}`, "event: message_stop"},
			{"/v1/chat/completions", `{"model":"gemini-4-carbon","reasoning_effort":"low","stream":true,"messages":[{"role":"user","content":"hi"}]}`, "data: [DONE]"},
			{"/v1/responses", `{"model":"gemini-4-carbon","reasoning":{"effort":"low"},"input":"hi"}`, `"output_text"`},
		} {
			t.Run(typ+tc.path, func(t *testing.T) {
				account := newAntigravityCompatAccount(typ)
				account.Credentials["api_key"] = "relay-key"
				account.Credentials["base_url"] = "https://relay.example"
				stream := `data: {"usageMetadata":{"promptTokenCount":41,"cachedContentTokenCount":30}}

data: {"candidates":[{"content":{"role":"model","parts":[{"text":"reason","thought":true},{"text":"answer"}]},"finishReason":"STOP"}],"usageMetadata":{"thoughtsTokenCount":3}}

data: {"usageMetadata":{"candidatesTokenCount":2,"thoughtsTokenCount":3}}

`
				upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream))}}}
				upstream.onCall = func(req *http.Request, _ *queuedHTTPUpstreamStub) {
					want := "/v1beta/models/gemini-4-carbon-low:streamGenerateContent"
					if typ == AccountTypeAPIKey {
						want = "/antigravity" + want
					} else {
						require.Equal(t, "Bearer relay-key", req.Header.Get("Authorization"))
					}
					require.Equal(t, "relay.example", req.URL.Host)
					require.Equal(t, want, req.URL.Path)
					require.Equal(t, "sse", req.URL.Query().Get("alt"))
					require.Equal(t, "relay-key", req.Header.Get("x-goog-api-key"))
				}
				s := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream)
				body := []byte(tc.body)
				c, rec := newAntigravityCompatContext(http.MethodPost, tc.path, body)
				var result *ForwardResult
				var err error
				switch tc.path {
				case "/v1/messages":
					result, err = s.Forward(t.Context(), c, account, body, false)
				case "/v1/chat/completions":
					result, err = s.ForwardAsChatCompletions(t.Context(), c, account, body, nil)
				default:
					result, err = s.ForwardAsResponses(t.Context(), c, account, body, nil)
				}
				require.NoError(t, err, rec.Body.String())
				require.Len(t, upstream.requestBodies, 1)
				wire := gjson.ParseBytes(upstream.requestBodies[0])
				require.True(t, wire.Get("contents").IsArray())
				require.False(t, wire.Get("messages").Exists())
				require.False(t, wire.Get("request").Exists())
				require.Contains(t, rec.Body.String(), tc.marker)
				require.Contains(t, rec.Body.String(), "answer")
				require.Contains(t, rec.Body.String(), "reason")
				require.Equal(t, 30, result.Usage.CacheReadInputTokens)
				require.Equal(t, 11, result.Usage.InputTokens)
				require.Equal(t, 5, result.Usage.OutputTokens)
			})
		}
	}
}
