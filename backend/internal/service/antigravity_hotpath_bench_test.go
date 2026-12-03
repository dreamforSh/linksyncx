//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
)

// Antigravity 转发热路径基准：请求体改写 + 协议转换（到达上游前）、SSE 流式转换、选号。
//
//	go test -tags=unit ./internal/service/ -run '^$' -bench 'AntigravityHotpath' -benchmem
//
// to-upstream-ms 是从调用 Forward 到 httpUpstream.Do 被调用的平均耗时（TTFT 中网关自身的部分）。

type hotpathUpstreamStub struct {
	start     time.Time
	toUpNanos atomic.Int64
	calls     atomic.Int64
	sse       []byte
}

func (s *hotpathUpstreamStub) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	s.toUpNanos.Add(int64(time.Since(s.start)))
	s.calls.Add(1)
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(bytes.NewReader(s.sse)),
	}, nil
}

func (s *hotpathUpstreamStub) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return s.Do(req, proxyURL, accountID, concurrency)
}

func hotpathSSE(events int) []byte {
	var b bytes.Buffer
	for i := 0; i < events; i++ {
		fmt.Fprintf(&b, "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"token %d of the answer \"}]}}],\"modelVersion\":\"claude-sonnet-4-5\",\"responseId\":\"r1\"}}\n\n", i)
	}
	b.WriteString("data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"done\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":1200,\"candidatesTokenCount\":64,\"cachedContentTokenCount\":900,\"totalTokenCount\":1264},\"modelVersion\":\"claude-sonnet-4-5\",\"responseId\":\"r1\"}}\n\n")
	return b.Bytes()
}

// hotpathClaudeBody 构造 Claude Code 形态的请求体（model, messages, system, tools, metadata, max_tokens, thinking, stream），
// 用多轮 tool_use / tool_result 把体积撑到 targetBytes 左右。
func hotpathClaudeBody(targetBytes int) []byte {
	tools := make([]map[string]any, 0, 24)
	for i := 0; i < 24; i++ {
		tools = append(tools, map[string]any{
			"name":        fmt.Sprintf("tool_%02d", i),
			"description": strings.Repeat("Performs an operation on the workspace. ", 6),
			"input_schema": map[string]any{
				"$schema":    "http://json-schema.org/draft-07/schema#",
				"type":       "object",
				"properties": map[string]any{"path": map[string]any{"type": "string", "description": "file path"}, "limit": map[string]any{"type": "integer", "minimum": 1}},
				"required":   []string{"path"},
			},
		})
	}
	messages := []map[string]any{}
	chunk := strings.Repeat("The quick brown fox jumps over the lazy dog while reading source files. ", 30)
	for turn := 0; ; turn++ {
		id := fmt.Sprintf("toolu_%04d", turn)
		messages = append(messages,
			map[string]any{"role": "user", "content": []map[string]any{{"type": "text", "text": fmt.Sprintf("Step %d: %s", turn, chunk)}}},
			map[string]any{"role": "assistant", "content": []map[string]any{
				{"type": "text", "text": "Looking at it now."},
				{"type": "tool_use", "id": id, "name": "tool_01", "input": map[string]any{"path": fmt.Sprintf("src/file_%d.go", turn)}},
			}},
			map[string]any{"role": "user", "content": []map[string]any{{"type": "tool_result", "tool_use_id": id, "content": chunk}}},
		)
		body, _ := json.Marshal(map[string]any{"model": "claude-sonnet-4-5", "messages": messages})
		if len(body) >= targetBytes {
			break
		}
	}
	messages = append(messages, map[string]any{"role": "user", "content": "Please continue."})
	body, _ := json.Marshal(map[string]any{
		"model":    "claude-sonnet-4-5",
		"messages": messages,
		"system": []map[string]any{
			{"type": "text", "text": "You are Claude Code, Anthropic's official CLI for Claude."},
			{"type": "text", "text": strings.Repeat("Follow the repository conventions. ", 40), "cache_control": map[string]any{"type": "ephemeral"}},
		},
		"tools":      tools,
		"metadata":   map[string]any{"user_id": "user_" + strings.Repeat("a", 64) + "_account__session_11111111-2222-3333-4444-555555555555"},
		"max_tokens": 32000,
		"thinking":   map[string]any{"type": "enabled", "budget_tokens": 8000},
		"stream":     true,
	})
	return body
}

func hotpathGeminiBody(targetBytes int) []byte {
	contents := []map[string]any{}
	chunk := strings.Repeat("Gemini native request text with plenty of tokens to process. ", 30)
	for turn := 0; ; turn++ {
		contents = append(contents,
			map[string]any{"role": "user", "parts": []map[string]any{{"text": fmt.Sprintf("Turn %d %s", turn, chunk)}}},
			map[string]any{"role": "model", "parts": []map[string]any{{"text": chunk}}},
		)
		body, _ := json.Marshal(map[string]any{"contents": contents})
		if len(body) >= targetBytes {
			break
		}
	}
	contents = append(contents, map[string]any{"role": "user", "parts": []map[string]any{{"text": "continue"}}})
	body, _ := json.Marshal(map[string]any{
		"contents":          contents,
		"systemInstruction": map[string]any{"parts": []map[string]any{{"text": "Be concise."}}},
		"generationConfig":  map[string]any{"maxOutputTokens": 8192, "thinkingConfig": map[string]any{"thinkingBudget": 4096}},
		"tools":             []map[string]any{{"functionDeclarations": []map[string]any{{"name": "read_file", "parameters": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}}}}},
	})
	return body
}

func hotpathAccount() *Account {
	return &Account{
		ID: 777, Name: "bench", Platform: PlatformAntigravity, Type: AccountTypeOAuth, Status: StatusActive, Concurrency: 8,
		CreatedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		Credentials: map[string]any{"access_token": "ya29.bench", "project_id": "bench-project",
			"model_mapping": map[string]any{"claude-sonnet-4-5": "claude-sonnet-4-5", "gemini-3-flash": "gemini-3-flash"}},
	}
}

func hotpathService(up *hotpathUpstreamStub) *AntigravityGatewayService {
	return &AntigravityGatewayService{
		settingService: NewSettingService(&antigravitySettingRepoStub{}, &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}),
		tokenProvider:  &AntigravityTokenProvider{},
		httpUpstream:   up,
	}
}

var hotpathSizes = []struct {
	name  string
	bytes int
}{{"120KB", 120 << 10}, {"570KB", 570 << 10}, {"2MB", 2 << 20}}

func BenchmarkAntigravityHotpathClaudeToUpstream(b *testing.B) {
	gin.SetMode(gin.TestMode)
	for _, size := range hotpathSizes {
		body := hotpathClaudeBody(size.bytes)
		b.Run(size.name, func(b *testing.B) {
			up := &hotpathUpstreamStub{sse: hotpathSSE(2)}
			svc := hotpathService(up)
			account := hotpathAccount()
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
				up.start = time.Now()
				if _, err := svc.Forward(context.Background(), c, account, body, false); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(up.toUpNanos.Load())/float64(up.calls.Load())/1e6, "to-upstream-ms")
		})
	}
}

func BenchmarkAntigravityHotpathGeminiToUpstream(b *testing.B) {
	gin.SetMode(gin.TestMode)
	for _, size := range hotpathSizes {
		body := hotpathGeminiBody(size.bytes)
		b.Run(size.name, func(b *testing.B) {
			up := &hotpathUpstreamStub{sse: hotpathSSE(2)}
			svc := hotpathService(up)
			account := hotpathAccount()
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/antigravity/v1beta/models/gemini-3-flash:streamGenerateContent", bytes.NewReader(body))
				up.start = time.Now()
				if _, err := svc.ForwardGemini(context.Background(), c, account, "gemini-3-flash", "streamGenerateContent", true, body, false); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(up.toUpNanos.Load())/float64(up.calls.Load())/1e6, "to-upstream-ms")
		})
	}
}

// BenchmarkAntigravityHotpathSSE 测 Gemini SSE → Claude SSE 的流式转换：小请求体 + 500 个文本增量事件。
func BenchmarkAntigravityHotpathSSE(b *testing.B) {
	gin.SetMode(gin.TestMode)
	const events = 500
	body := hotpathClaudeBody(1)
	for _, path := range []string{"claude", "gemini"} {
		b.Run(path, func(b *testing.B) {
			up := &hotpathUpstreamStub{sse: hotpathSSE(events)}
			svc := hotpathService(up)
			account := hotpathAccount()
			gbody := hotpathGeminiBody(1)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				up.start = time.Now()
				var err error
				if path == "claude" {
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
					_, err = svc.Forward(context.Background(), c, account, body, false)
				} else {
					c.Request = httptest.NewRequest(http.MethodPost, "/antigravity/v1beta/models/gemini-3-flash:streamGenerateContent", bytes.NewReader(gbody))
					_, err = svc.ForwardGemini(context.Background(), c, account, "gemini-3-flash", "streamGenerateContent", true, gbody, false)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/events, "ns/event")
		})
	}
}

func BenchmarkAntigravityHotpathSelection(b *testing.B) {
	now := time.Now()
	candidates := make([]accountWithLoad, 0, 64)
	for i := 0; i < 64; i++ {
		acc := &Account{ID: int64(990000 + i), Platform: PlatformAntigravity, Type: AccountTypeOAuth}
		candidates = append(candidates, accountWithLoad{account: acc, loadInfo: &AccountLoadInfo{LoadRate: i % 50}})
		ttft := 800 + i*10
		reportAntigravityForwardOutcome(context.Background(), acc, &ForwardResult{FirstTokenMs: &ttft}, nil)
		recordAntigravityQuotaHeadroom(acc.ID, &UsageInfo{AntigravityQuotaGroups: []AntigravityQuotaGroup{
			{Label: "Claude and GPT models", Models: []string{"claude-sonnet-4-5"}, RemainingFraction: float64(i%10) / 10, ResetTime: now.Add(time.Hour).Format(time.RFC3339)},
		}}, now)
	}
	b.Cleanup(func() {
		for _, c := range candidates {
			antigravityRuntimeStats.accounts.Delete(c.account.ID)
			antigravityQuotaHeadroomRegistry.Delete(c.account.ID)
		}
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		set := filterByAntigravityQuotaHeadroom(candidates, "claude-sonnet-4-5", now)
		set = filterOutUnhealthyAntigravity(set)
		if selectByAntigravityHealth(set) == nil {
			b.Fatal("no selection")
		}
	}
}

// BenchmarkAntigravityHotpathModelMapping 测带已同步模型目录的账号上 GetModelMapping 的开销（一次转发约调用 8~12 次）。
func BenchmarkAntigravityHotpathModelMapping(b *testing.B) {
	models := map[string]any{}
	meta := map[string]any{}
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("gemini-model-%02d", i)
		models[id] = map[string]any{"display_name": id, "max_tokens": 1048576, "supports_thinking": true, "quota_info": map[string]any{"remaining_fraction": 0.5}}
		meta[id] = map[string]any{"context_window": 1048576, "max_output_tokens": 65536}
	}
	account := hotpathAccount()
	account.Extra = map[string]any{
		"antigravity_model_catalog": map[string]any{"source": "upstream", "synced_at": "2026-12-03T00:00:00Z", "models": models},
		"upstream_model_metadata":   map[string]any{"source": "upstream", "synced_at": "2026-12-03T00:00:00Z", "models": meta},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := 0; j < 10; j++ {
			if len(account.GetModelMapping()) == 0 {
				b.Fatal("empty mapping")
			}
		}
	}
}
