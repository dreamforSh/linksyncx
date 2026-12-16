//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestAntigravityGeminiCountTokensReturnsLocalEstimate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := []byte(`{"contents":[{"role":"user","parts":[{"text":"` + strings.Repeat("hello world ", 200) + `"}]}]}`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/antigravity/v1beta/models/gemini-3-flash:countTokens", nil)
	up := &hotpathUpstreamStub{}
	svc := hotpathService(up)
	if _, err := svc.ForwardGemini(context.Background(), c, hotpathAccount(), "gemini-3-flash", "countTokens", false, body, false); err != nil {
		t.Fatal(err)
	}
	var resp struct {
		TotalTokens int `json:"totalTokens"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.TotalTokens != estimateGeminiCountTokens(body) || resp.TotalTokens < 400 {
		t.Fatalf("countTokens should return the local estimate, got %d", resp.TotalTokens)
	}
	if up.calls.Load() != 0 {
		t.Fatal("countTokens must not reach the upstream")
	}
}

func TestAntigravityStickyStatsCountOnlyAntigravity(t *testing.T) {
	before := SnapshotAntigravitySticky()
	recordAntigravitySticky(&Account{Platform: PlatformAntigravity}, PlatformAnthropic, "hit")
	recordAntigravitySticky(nil, PlatformAntigravity, "no_binding")
	recordAntigravitySticky(&Account{Platform: PlatformAnthropic}, PlatformAnthropic, "hit")
	after := SnapshotAntigravitySticky()
	if after.Counts["hit"]-before.Counts["hit"] != 1 || after.Counts["no_binding"]-before.Counts["no_binding"] != 1 {
		t.Fatalf("unexpected counts: before %+v after %+v", before.Counts, after.Counts)
	}
	if after.Total-before.Total != 2 || after.HitRate <= 0 {
		t.Fatalf("unexpected totals: %+v", after)
	}
}

type memoryAntigravityCache struct {
	mu    sync.Mutex
	usage map[int64][]byte
}

func (m *memoryAntigravityCache) SetAntigravityQuotaHeadroom(context.Context, int64, []byte, time.Duration) error {
	return nil
}
func (m *memoryAntigravityCache) GetAntigravityQuotaHeadroom(context.Context, []int64) (map[int64][]byte, error) {
	return nil, nil
}
func (m *memoryAntigravityCache) SetAntigravityModelEnums(context.Context, []byte, time.Duration) error {
	return nil
}
func (m *memoryAntigravityCache) GetAntigravityModelEnums(context.Context) ([]byte, error) {
	return nil, nil
}
func (m *memoryAntigravityCache) SetAntigravityUsage(_ context.Context, id int64, payload []byte, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.usage == nil {
		m.usage = map[int64][]byte{}
	}
	m.usage[id] = payload
	return nil
}
func (m *memoryAntigravityCache) GetAntigravityUsage(_ context.Context, id int64) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.usage[id], nil
}

func TestSharedAntigravityUsageRoundTrip(t *testing.T) {
	cache := &memoryAntigravityCache{}
	svc := &AntigravityQuotaRefreshService{cache: cache}
	antigravityQuotaHeadroomPublisher.Store(svc)
	t.Cleanup(func() { antigravityQuotaHeadroomPublisher.CompareAndSwap(svc, nil) })

	now := time.Now()
	usage := &UsageInfo{UpdatedAt: &now, SubscriptionTier: "ULTRA", AntigravityQuotaGroups: []AntigravityQuotaGroup{{Label: "Gemini", RemainingFraction: 0.4}}}
	storeSharedAntigravityUsage(4201, usage, now)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if payload, _ := cache.GetAntigravityUsage(context.Background(), 4201); len(payload) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("shared usage was not written")
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, fetchedAt, ok := loadSharedAntigravityUsage(context.Background(), 4201)
	if !ok || got.SubscriptionTier != "ULTRA" || len(got.AntigravityQuotaGroups) != 1 || !fetchedAt.Equal(now) {
		t.Fatalf("unexpected shared usage: %+v ok=%v", got, ok)
	}
	// 错误结果不共享。
	storeSharedAntigravityUsage(4202, &UsageInfo{Error: "boom"}, now)
	time.Sleep(50 * time.Millisecond)
	if _, _, ok := loadSharedAntigravityUsage(context.Background(), 4202); ok {
		t.Fatal("errored usage must not be shared")
	}
}

func TestCachedAntigravityUsageDoesNotMutateSharedEntry(t *testing.T) {
	s := &AccountUsageService{cache: NewUsageCache()}
	reset := time.Now().Add(time.Hour)
	entry := &UsageInfo{FiveHour: &UsageProgress{ResetsAt: &reset, RemainingSeconds: 1}}
	s.cache.antigravityCache.Store(int64(4301), &antigravityUsageCache{usageInfo: entry, timestamp: time.Now()})
	got, ok := s.cachedAntigravityUsage(4301, [32]byte{}, false)
	if !ok || got.FiveHour.RemainingSeconds < 3000 {
		t.Fatalf("remaining seconds not recalculated: %+v", got)
	}
	if entry.FiveHour.RemainingSeconds != 1 {
		t.Fatal("cached entry must not be mutated in place")
	}
}
