//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// countingReasoningCache counts reasoning cache round trips.
type countingReasoningCache struct {
	stubGatewayCache
	mu     sync.Mutex
	stored map[string]string
	gets   map[string]int
	sets   map[string]int
	getErr error
}

func newCountingReasoningCache(stored map[string]string) *countingReasoningCache {
	return &countingReasoningCache{stored: stored, gets: map[string]int{}, sets: map[string]int{}}
}

func (c *countingReasoningCache) SetReasoningContent(_ context.Context, itemID, content string, _ time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sets[itemID]++
	c.stored[itemID] = content
	return nil
}

func (c *countingReasoningCache) GetReasoningContent(_ context.Context, itemID string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gets[itemID]++
	if c.getErr != nil {
		return "", c.getErr
	}
	if v, ok := c.stored[itemID]; ok {
		return v, nil
	}
	return "", ErrReasoningContentNotFound
}

func (c *countingReasoningCache) counts(itemID string) (gets, sets int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gets[itemID], c.sets[itemID]
}

func forwardReasoningHistoryTurn(t *testing.T, svc *OpenAIGatewayService, upstream *httpUpstreamRecorder) {
	t.Helper()
	body := []byte(`{
		"model":"deepseek-reasoner",
		"stream":false,
		"input":[
			{"type":"reasoning","id":"item_plain","summary":[{"type":"summary_text","text":"plain thinking"}]},
			{"type":"function_call","call_id":"call_0","name":"get_value","arguments":"{}"},
			{"type":"function_call_output","call_id":"call_0","output":"ok"},
			{"type":"reasoning","id":"item_enc","summary":[],"encrypted_content":"opaque"},
			{"type":"function_call","call_id":"call_1","name":"get_value","arguments":"{}"},
			{"type":"function_call_output","call_id":"call_1","output":"ok"},
			{"type":"reasoning","id":"item_gone","summary":[],"encrypted_content":"opaque"},
			{"type":"function_call","call_id":"call_2","name":"get_value","arguments":"{}"},
			{"type":"function_call_output","call_id":"call_2","output":"ok"},
			{"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}
		]
	}`)
	upstream.resp = &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(
			`{"id":"chatcmpl_memo","object":"chat.completion","model":"deepseek-reasoner","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
		)),
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	_, err := svc.Forward(context.Background(), c, forceChatResponsesFallbackAccount(), body)
	require.NoError(t, err)
}

// A conversation replays the same reasoning items every turn. After the first
// turn the gateway must neither re-read nor re-write them in Redis, and the
// upstream body must stay the same.
func TestResponsesChatFallbackReasoningCacheRoundTripsOncePerItem(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cache := newCountingReasoningCache(map[string]string{"item_enc": "cached thinking"})
	upstream := &httpUpstreamRecorder{}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream, cache: cache}

	forwardReasoningHistoryTurn(t, svc, upstream)
	firstBody := append([]byte(nil), upstream.lastBody...)
	require.Equal(t, "plain thinking", gjson.GetBytes(firstBody, "messages.0.reasoning_content").String())
	require.Equal(t, "cached thinking", gjson.GetBytes(firstBody, "messages.2.reasoning_content").String())
	require.Eventually(t, func() bool {
		_, sets := cache.counts("item_plain")
		return sets == 1
	}, 2*time.Second, 5*time.Millisecond)

	for turn := 0; turn < 3; turn++ {
		forwardReasoningHistoryTurn(t, svc, upstream)
		require.Equal(t, string(firstBody), string(upstream.lastBody))
	}
	// Give a stray background refresh the chance to show up before counting.
	time.Sleep(50 * time.Millisecond)

	gets, sets := cache.counts("item_plain")
	require.Equal(t, 0, gets, "plaintext items are never looked up")
	require.Equal(t, 1, sets, "a replayed plaintext item is written once, not every turn")
	gets, sets = cache.counts("item_enc")
	require.Equal(t, 1, gets, "a cached item is read from Redis once")
	require.Equal(t, 0, sets)
	gets, _ = cache.counts("item_gone")
	require.Equal(t, 1, gets, "a definite miss is remembered for a while")
}

// A Redis error is not a miss: the next request asks again.
func TestReasoningContentByIDDoesNotRememberRedisErrors(t *testing.T) {
	cache := newCountingReasoningCache(map[string]string{})
	cache.getErr = errors.New("redis down")
	svc := &OpenAIGatewayService{cache: cache}
	require.Equal(t, "", svc.reasoningContentByID("item"))
	require.Equal(t, "", svc.reasoningContentByID("item"))
	gets, _ := cache.counts("item")
	require.Equal(t, 2, gets)
}

func TestReasoningContentMemoRefreshAndEviction(t *testing.T) {
	memo := newReasoningContentMemo()
	now := time.Unix(1_800_000_000, 0)
	require.True(t, memo.needsWrite("a", "x", now))
	memo.noteWritten("a", "x", now)
	require.False(t, memo.needsWrite("a", "x", now.Add(reasoningMemoRefreshInterval-time.Second)))
	require.True(t, memo.needsWrite("a", "x", now.Add(reasoningMemoRefreshInterval)))
	require.True(t, memo.needsWrite("a", "y", now), "changed text is written again")

	memo.noteRead("b", "z")
	require.True(t, memo.needsWrite("b", "z", now), "a read does not prove a recent write")
	content, found := memo.lookup("b", now)
	require.True(t, found)
	require.Equal(t, "z", content)

	memo.noteMiss("c", now)
	_, found = memo.lookup("c", now.Add(reasoningMemoMissTTL-time.Second))
	require.True(t, found)
	_, found = memo.lookup("c", now.Add(reasoningMemoMissTTL))
	require.False(t, found, "an expired miss asks Redis again")

	big := strings.Repeat("r", reasoningMemoMaxBytes/32)
	for i := 0; i < 64; i++ {
		memo.noteWritten(string(rune('A'+i)), big, now)
	}
	memo.mu.Lock()
	require.LessOrEqual(t, memo.bytes, reasoningMemoMaxBytes)
	require.Less(t, len(memo.entries), 64)
	memo.mu.Unlock()
}
