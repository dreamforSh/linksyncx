//go:build unit

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type antigravityAuditUsageRepo struct {
	service.UsageLogRepository
	mu   sync.Mutex
	logs []*service.UsageLog
}

func (r *antigravityAuditUsageRepo) Create(_ context.Context, log *service.UsageLog) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, log)
	return true, nil
}

func (r *antigravityAuditUsageRepo) recorded() []*service.UsageLog {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*service.UsageLog(nil), r.logs...)
}

type antigravityAuditReadError struct{}

func (antigravityAuditReadError) Read([]byte) (int, error) {
	return 0, errors.New("audit upstream body interrupted")
}

type antigravityAuditUpstream struct {
	service.HTTPUpstream
	partial  bool
	requests [][]byte
	paths    []string
	tokens   []string
}

func (u *antigravityAuditUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, concurrency)
}

func (u *antigravityAuditUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.requests = append(u.requests, body)
	u.paths = append(u.paths, req.URL.Path)
	u.tokens = append(u.tokens, req.Header.Get("Authorization"))
	// This fake implements the transport boundary itself: no HTTP client, DNS,
	// Google request, or credential lookup is involved.
	frame := `{"response":{"responseId":"audit-response","candidates":[{"content":{"role":"model","parts":[{"text":"Audit answer"}]}}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":5,"totalTokenCount":16}}}`
	frames := "data: " + frame + "\n\n"
	var reader io.Reader = strings.NewReader(frames)
	contentType := "text/event-stream"
	if strings.HasSuffix(req.URL.Path, EndpointMessages) && !gjson.GetBytes(body, "stream").Bool() {
		contentType = "application/json"
		reader = strings.NewReader(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"Audit answer"}],"stop_reason":"end_turn","usage":{"input_tokens":11,"output_tokens":5}}`)
	} else if strings.HasSuffix(req.URL.Path, EndpointMessages) {
		reader = strings.NewReader(`event: message_start
data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"usage":{"input_tokens":11,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Audit answer"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}

event: message_stop
data: {"type":"message_stop"}

`)
	} else if u.partial {
		reader = io.MultiReader(reader, antigravityAuditReadError{})
	} else {
		frames += "data: " + `{"response":{"responseId":"audit-response","candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":5,"totalTokenCount":16}}}` + "\n\n"
		reader = strings.NewReader(frames)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {contentType}, "X-Request-Id": {"antigravity-audit-request"}},
		Body:       io.NopCloser(reader),
		Request:    req,
	}, nil
}

func newAntigravityAuditHandler(t *testing.T, upstream *antigravityAuditUpstream) (*GatewayHandler, *service.APIKey, *service.Account, *antigravityAuditUsageRepo) {
	t.Helper()
	group := &service.Group{ID: 19014, Hydrated: true, Platform: service.PlatformGemini, Status: service.StatusActive, RateMultiplier: 1}
	account := &service.Account{
		ID: 19015, Name: "audit-fake-antigravity", Platform: service.PlatformAntigravity, Type: service.AccountTypeOAuth,
		Credentials: map[string]any{
			"access_token": "audit-fake-access-token", "project_id": "audit-fake-project",
			"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
			"model_mapping": map[string]any{"gemini-2.5-pro": "gemini-2.5-pro"},
		},
		Extra:         map[string]any{"mixed_scheduling": true},
		Concurrency:   1,
		Priority:      1,
		Status:        service.StatusActive,
		Schedulable:   true,
		AccountGroups: []service.AccountGroup{{AccountID: 19015, GroupID: group.ID}},
	}
	apiKey := &service.APIKey{
		ID: 19016, UserID: 19017, GroupID: &group.ID, Status: service.StatusActive, Group: group,
		User: &service.User{ID: 19017, Concurrency: 3, Balance: 100},
	}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	repo := &antigravityAuditUsageRepo{}
	snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: []*service.Account{account}}, nil, nil, nil, nil)
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	pool := service.NewUsageRecordWorkerPoolWithOptions(service.UsageRecordWorkerPoolOptions{
		WorkerCount: 1, QueueSize: 8, TaskTimeout: time.Second,
	})
	t.Cleanup(pool.Stop)
	gateway := service.NewGatewayService(
		nil, &fakeGroupRepo{group: group}, repo, nil, nil, nil, nil, nil, cfg, snapshot,
		nil, service.NewBillingService(cfg, nil), nil, billingCache, nil, upstream,
		service.NewDeferredService(nil, nil, time.Hour),
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	h := &GatewayHandler{
		gatewayService: gateway, cfg: cfg, billingCacheService: billingCache, usageRecordWorkerPool: pool,
		concurrencyHelper:         NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0),
		maxAccountSwitches:        1,
		maxAccountSwitchesGemini:  1,
		antigravityGatewayService: service.NewAntigravityGatewayService(nil, nil, nil, service.NewAntigravityTokenProvider(nil, nil, nil), nil, upstream, nil, nil),
	}
	return h, apiKey, account, repo
}

func antigravityAuditContext(t *testing.T, apiKey *service.APIKey, body []byte) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("User-Agent", "audit-fake-client/1.0")
	c.Request.Header.Set("session_id", "audit-client-session")
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, apiKey.Group))
	c.Set(string(middleware.ContextKeyAPIKey), apiKey)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: apiKey.UserID, Concurrency: apiKey.User.Concurrency})
	return c, rec
}

func TestAntigravityMessagesMixedSchedulingOnlyAffectsOtherGroups(t *testing.T) {
	for _, group := range []string{service.PlatformAntigravity, service.PlatformComposite, service.PlatformGemini, service.PlatformAnthropic} {
		t.Run(group, func(t *testing.T) {
			upstream := &antigravityAuditUpstream{}
			h, key, account, _ := newAntigravityAuditHandler(t, upstream)
			key.Group.Platform = group
			body := []byte(`{"model":"gemini-2.5-pro","max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`)
			delete(account.Extra, "mixed_scheduling")
			c, rec := antigravityAuditContext(t, key, body)
			c.Request.Header.Set("User-Agent", "claude-cli/2.1.0 (external, cli)")
			if group == service.PlatformComposite {
				c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), service.PlatformAntigravity))
			}
			h.Messages(c)
			if group == service.PlatformGemini || group == service.PlatformAnthropic {
				require.Empty(t, upstream.requests)
				require.GreaterOrEqual(t, rec.Code, 400)
				return
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, []string{EndpointAntigravityGenerateContent}, upstream.paths)
			require.Equal(t, EndpointGeminiModels, GetUpstreamEndpoint(c, account.Platform))
			if group == service.PlatformAntigravity {
				c, rec = antigravityAuditContext(t, key, body)
				c.Request.URL.Path = "/antigravity/v1/messages"
				c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.ForcePlatform, service.PlatformAntigravity))
				c.Set(string(middleware.ContextKeyForcePlatform), service.PlatformAntigravity)
				h.Messages(c)
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Equal(t, []string{EndpointAntigravityGenerateContent, EndpointAntigravityGenerateContent}, upstream.paths)
			}
		})
	}
}

func TestAntigravityTextHandlersRouteByEffectiveModel(t *testing.T) {
	for _, path := range []string{EndpointChatCompletions, EndpointResponses, EndpointMessages} {
		for _, typ := range []string{service.AccountTypeAPIKey, service.AccountTypeUpstream, service.AccountTypeOAuth} {
			for _, tc := range []struct{ alias, model, endpoint string }{
				{"claude-alias", "gemini-2.5-pro", EndpointGeminiModels},
				{"gemini-alias", "claude-sonnet-4-6", EndpointMessages},
			} {
				for _, group := range []string{service.PlatformAntigravity, service.PlatformComposite} {
					t.Run(group+"/"+typ+path+"/"+tc.alias, func(t *testing.T) {
						upstream := &antigravityAuditUpstream{}
						h, key, account, repo := newAntigravityAuditHandler(t, upstream)
						key.Group.Platform = group
						key.Group.AllowMessagesDispatch = false
						delete(account.Extra, "mixed_scheduling")
						account.Type = typ
						if typ != service.AccountTypeOAuth {
							account.Credentials = map[string]any{"base_url": "https://relay.example", "api_key": "relay-key"}
						}
						account.Credentials["model_mapping"] = map[string]any{tc.alias: tc.model}
						body := fmt.Sprintf(`{"model":%q,"max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`, tc.alias)
						if path == EndpointResponses {
							body = fmt.Sprintf(`{"model":%q,"input":"hello"}`, tc.alias)
						}
						c, rec := antigravityAuditContext(t, key, []byte(body))
						c.Request.URL.Path = path
						if group == service.PlatformComposite {
							c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), service.PlatformAntigravity))
						}
						c.Request.Header.Set("User-Agent", "claude-cli/2.1.0 (external, cli)")
						switch path {
						case EndpointMessages:
							h.Messages(c)
						case EndpointChatCompletions:
							h.ChatCompletions(c)
						case EndpointResponses:
							h.Responses(c)
						}
						h.usageRecordWorkerPool.Stop()
						require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
						require.Contains(t, rec.Body.String(), "Audit answer")
						require.Len(t, upstream.paths, 1)
						payload := upstream.requests[0]
						wantPath := EndpointMessages
						switch {
						case typ == service.AccountTypeOAuth:
							wantPath = EndpointAntigravityGenerateContent
							require.Equal(t, tc.model, gjson.GetBytes(payload, "model").String())
							require.True(t, gjson.GetBytes(payload, "request.contents").IsArray())
						case tc.endpoint == EndpointGeminiModels:
							wantPath = EndpointGeminiModels + "/" + tc.model + ":streamGenerateContent"
							require.True(t, gjson.GetBytes(payload, "contents").IsArray())
							require.False(t, gjson.GetBytes(payload, "messages").Exists())
						default:
							require.Equal(t, tc.model, gjson.GetBytes(payload, "model").String())
							require.True(t, gjson.GetBytes(payload, "messages").IsArray())
						}
						if typ == service.AccountTypeAPIKey {
							wantPath = "/antigravity" + wantPath
						}
						require.Equal(t, wantPath, upstream.paths[0])
						require.Equal(t, tc.model, c.GetString(service.OpsUpstreamModelKey))
						require.Equal(t, path, GetInboundEndpoint(c))
						require.Equal(t, tc.endpoint, GetUpstreamEndpoint(c, account.Platform))
						logs := repo.recorded()
						require.Len(t, logs, 1)
						require.Equal(t, &path, logs[0].InboundEndpoint)
						require.Equal(t, &tc.endpoint, logs[0].UpstreamEndpoint)
					})
				}
			}
		}
	}
}

func TestAntigravityOAuthGeminiCarbonEndpoint(t *testing.T) {
	for _, path := range []string{EndpointResponses, EndpointGeminiModels, EndpointAntigravityGenerateContent} {
		t.Run(path, func(t *testing.T) {
			upstream := &antigravityAuditUpstream{}
			h, key, account, repo := newAntigravityAuditHandler(t, upstream)
			key.Group.Platform = service.PlatformAntigravity
			account.Credentials["model_mapping"] = map[string]any{"gemini-4-carbon": "gemini-4-carbon"}
			body := `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
			want := EndpointGeminiModels
			switch path {
			case EndpointResponses:
				body = `{"model":"gemini-4-carbon","input":"hello","stream":true}`
			case EndpointAntigravityGenerateContent:
				body = `{"model":"gemini-4-carbon","request":` + body + `}`
				want = EndpointAntigravityGenerateContent
			}
			c, rec := antigravityAuditContext(t, key, []byte(body))
			c.Request.URL.Path = path
			if path == EndpointResponses {
				h.Responses(c)
			} else {
				c.Set(string(middleware.ContextKeyForcePlatform), service.PlatformAntigravity)
				c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.ForcePlatform, service.PlatformAntigravity))
				if path == EndpointGeminiModels {
					const action = "/gemini-4-carbon:streamGenerateContent"
					c.Request.URL.Path = "/antigravity" + path + action
					c.Params = gin.Params{{Key: "modelAction", Value: action}}
					h.GeminiV1BetaModels(c)
				} else {
					c.Params = gin.Params{{Key: AntigravityV1InternalActionParam, Value: ":streamGenerateContent"}}
					h.AntigravityV1Internal(c)
				}
			}
			h.usageRecordWorkerPool.Stop()
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Len(t, upstream.requests, 1)
			require.True(t, gjson.GetBytes(upstream.requests[0], "request.contents").IsArray())
			require.Equal(t, "gemini-4-carbon", gjson.GetBytes(upstream.requests[0], "model").String())
			require.Equal(t, path, GetInboundEndpoint(c))
			require.Equal(t, want, GetUpstreamEndpoint(c, account.Platform))
			logs := repo.recorded()
			require.Len(t, logs, 1)
			require.Equal(t, &path, logs[0].InboundEndpoint)
			require.Equal(t, &want, logs[0].UpstreamEndpoint)
		})
	}
}

func TestAntigravityTextPartialUsageKeepsModelEndpoint(t *testing.T) {
	for _, tc := range []struct{ path, body, model, endpoint string }{
		{EndpointChatCompletions, `{"model":"alias","stream":true,"messages":[{"role":"user","content":"hi"}]}`, "gemini-2.5-pro", EndpointGeminiModels},
		{EndpointResponses, `{"model":"alias","stream":true,"input":"hi"}`, "claude-sonnet-4-6", EndpointMessages},
	} {
		t.Run(tc.path, func(t *testing.T) {
			upstream := &antigravityAuditUpstream{partial: true}
			h, key, account, repo := newAntigravityAuditHandler(t, upstream)
			key.Group.Platform = service.PlatformAntigravity
			account.Credentials["model_mapping"] = map[string]any{"alias": tc.model}
			c, _ := antigravityAuditContext(t, key, []byte(tc.body))
			c.Request.URL.Path = tc.path
			if tc.path == EndpointChatCompletions {
				h.ChatCompletions(c)
			} else {
				h.Responses(c)
			}
			h.usageRecordWorkerPool.Stop()
			require.Len(t, upstream.paths, 1)
			logs := repo.recorded()
			require.Len(t, logs, 1)
			require.Equal(t, uint64(1), h.usageRecordWorkerPool.Stats().SubmittedTasks)
			require.True(t, logs[0].UsageIncomplete)
			require.Equal(t, &tc.path, logs[0].InboundEndpoint)
			require.Equal(t, &tc.endpoint, logs[0].UpstreamEndpoint)
		})
	}
}

func TestAntigravityAuditMessagesGeminiMixedProtocol(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, partial := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%t/partial=%t", stream, partial), func(t *testing.T) {
				upstream := &antigravityAuditUpstream{partial: partial}
				h, apiKey, account, repo := newAntigravityAuditHandler(t, upstream)
				body := []byte(fmt.Sprintf(`{"model":"gemini-2.5-pro","stream":%t,"max_tokens":64,"messages":[{"role":"user","content":"Audit greeting"}]}`, stream))
				c, rec := antigravityAuditContext(t, apiKey, body)
				h.Messages(c)
				h.usageRecordWorkerPool.Stop()

				selected, ok := c.Get(opsAccountIDKey)
				require.True(t, ok)
				require.Equal(t, account.ID, selected, "the real handler must select the mixed Antigravity account from the Gemini group")
				require.Len(t, upstream.requests, 1, "a delivered/partial response must never launch another upstream attempt")
				require.Equal(t, []string{EndpointAntigravityGenerateContent}, upstream.paths)
				require.Equal(t, EndpointMessages, GetInboundEndpoint(c))
				require.Equal(t, EndpointGeminiModels, GetUpstreamEndpoint(c, account.Platform))
				payload := upstream.requests[0]
				require.True(t, gjson.GetBytes(payload, "request.contents").IsArray(), string(payload))
				require.False(t, gjson.GetBytes(payload, "messages").Exists(), "Anthropic messages must be converted before reaching Antigravity")
				require.False(t, gjson.GetBytes(payload, "request.messages").Exists())
				require.Contains(t, gjson.GetBytes(payload, "request.contents").Raw, "Audit greeting")
				require.Equal(t, []string{"Bearer audit-fake-access-token"}, upstream.tokens)

				if stream {
					require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
					require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
					require.Contains(t, rec.Body.String(), "event: message_start")
					require.Contains(t, rec.Body.String(), "event: content_block_delta")
					require.Contains(t, rec.Body.String(), "Audit answer")
					if !partial {
						require.Contains(t, rec.Body.String(), "event: message_stop")
					}
				} else if !partial {
					require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
					var response map[string]any
					require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
					require.Equal(t, "message", response["type"])
					require.Equal(t, "assistant", response["role"])
					require.Equal(t, "gemini-2.5-pro", response["model"])
					require.Contains(t, rec.Body.String(), "Audit answer")
					require.NotContains(t, response, "candidates")
				} else {
					require.GreaterOrEqual(t, rec.Code, http.StatusInternalServerError, rec.Body.String())
					require.Equal(t, "error", gjson.GetBytes(rec.Body.Bytes(), "type").String())
				}
				require.NotContains(t, rec.Body.String(), `"candidates"`, "the Messages endpoint must never leak a Gemini response envelope")
				require.NotContains(t, rec.Body.String(), `"usageMetadata"`)
				logs := repo.recorded()
				require.Len(t, logs, 1, "normal and partial paths must each submit usage exactly once, never both partial and success billing")
				require.Equal(t, EndpointMessages, *logs[0].InboundEndpoint)
				require.Equal(t, EndpointGeminiModels, *logs[0].UpstreamEndpoint)
				require.Equal(t, 11, logs[0].InputTokens)
				require.Equal(t, 5, logs[0].OutputTokens)
				require.Equal(t, partial, logs[0].UsageIncomplete)
				require.Equal(t, uint64(1), h.usageRecordWorkerPool.Stats().SubmittedTasks)
				require.Zero(t, h.usageRecordWorkerPool.Stats().FailedTasks)
			})
		}
	}
}

func TestAntigravityAuditPartialUsageSubmission(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*service.RecordUsageInput) *service.RecordUsageInput
		err    error
		want   int
	}{
		{name: "positive usage and interruption", err: io.ErrUnexpectedEOF, want: 1},
		{name: "positive usage and disconnect", err: context.Canceled, want: 1},
		{name: "nil input", mutate: func(*service.RecordUsageInput) *service.RecordUsageInput { return nil }, err: io.ErrUnexpectedEOF},
		{name: "nil result", mutate: func(in *service.RecordUsageInput) *service.RecordUsageInput { in.Result = nil; return in }, err: io.ErrUnexpectedEOF},
		{name: "zero usage", mutate: func(in *service.RecordUsageInput) *service.RecordUsageInput {
			in.Result.Usage = service.ClaudeUsage{}
			return in
		}, err: io.ErrUnexpectedEOF},
		{name: "nil account", mutate: func(in *service.RecordUsageInput) *service.RecordUsageInput { in.Account = nil; return in }, err: io.ErrUnexpectedEOF},
		{name: "nil api key", mutate: func(in *service.RecordUsageInput) *service.RecordUsageInput { in.APIKey = nil; return in }, err: io.ErrUnexpectedEOF},
		{name: "other platform", mutate: func(in *service.RecordUsageInput) *service.RecordUsageInput {
			in.Account.Platform = service.PlatformGemini
			return in
		}, err: io.ErrUnexpectedEOF},
		{name: "failover is billed by eventual result", err: &service.UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable}},
		{name: "wrapped failover is not billed twice", err: fmt.Errorf("wrapped: %w", &service.UpstreamFailoverError{StatusCode: http.StatusBadGateway})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, apiKey, account, repo := newAntigravityAuditHandler(t, &antigravityAuditUpstream{})
			body := []byte(`{"model":"gemini-2.5-pro","messages":[{"role":"user","content":"partial"}]}`)
			c, _ := antigravityAuditContext(t, apiKey, body)
			input := &service.RecordUsageInput{
				Result: &service.ForwardResult{
					RequestID: "audit-partial-request", Model: "gemini-2.5-pro", Stream: true, UsageIncomplete: true,
					Usage: service.ClaudeUsage{InputTokens: 11, OutputTokens: 5},
				},
				APIKey: apiKey, Account: account,
			}
			if tt.mutate != nil {
				input = tt.mutate(input)
			}
			require.NotPanics(t, func() { h.recordPartialAntigravityUsage(c, tt.err, body, input) })
			h.usageRecordWorkerPool.Stop()
			require.Equal(t, uint64(tt.want), h.usageRecordWorkerPool.Stats().SubmittedTasks)
			require.Zero(t, h.usageRecordWorkerPool.Stats().FailedTasks)
			logs := repo.recorded()
			require.Len(t, logs, tt.want)
			if tt.want == 1 {
				require.Same(t, apiKey.User, input.User)
				require.Equal(t, service.PlatformGemini, input.QuotaPlatform)
				require.Equal(t, "/v1/messages", input.InboundEndpoint)
				require.Equal(t, "audit-fake-client/1.0", input.UserAgent)
				require.Equal(t, "audit-client-session", input.SessionID)
				require.Equal(t, service.HashUsageRequestPayload(body), input.RequestPayloadHash)
				require.Equal(t, account.ID, logs[0].AccountID)
				require.Equal(t, 11, logs[0].InputTokens)
				require.Equal(t, 5, logs[0].OutputTokens)
				require.True(t, logs[0].UsageIncomplete)
			}
		})
	}
}
