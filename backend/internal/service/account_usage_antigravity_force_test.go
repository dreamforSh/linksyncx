//go:build unit

package service

import (
	"crypto/sha256"
	"testing"
	"time"
)

// A manual refresh (force=true) must not be answered from the antigravity usage cache: an
// account upgraded or reset upstream otherwise keeps showing old figures for the cache TTL.
func TestCachedAntigravityUsage_ForceSkipsFreshCache(t *testing.T) {
	s := &AccountUsageService{cache: NewUsageCache()}
	resetsAt := time.Now().Add(2 * time.Hour)
	stored := &UsageInfo{FiveHour: &UsageProgress{ResetsAt: &resetsAt}}
	tokenHash := sha256.Sum256([]byte("test-token"))
	s.cache.antigravityCache.Store(int64(6), &antigravityUsageCache{accessTokenHash: tokenHash, usageInfo: stored, timestamp: time.Now()})

	usage, ok := s.cachedAntigravityUsage(6, tokenHash, false)
	if !ok || usage == nil || usage.FiveHour == nil || usage.FiveHour.ResetsAt != stored.FiveHour.ResetsAt {
		t.Fatalf("fresh cache should answer a normal query, got ok=%v", ok)
	}
	if usage.FiveHour.RemainingSeconds <= 0 {
		t.Fatalf("remaining seconds should be recalculated, got %d", usage.FiveHour.RemainingSeconds)
	}
	// 返回副本：并发读者共享的缓存对象不被原地改写。
	if usage == stored || stored.FiveHour.RemainingSeconds != 0 {
		t.Fatalf("cached entry must not be returned or mutated in place")
	}
	if usage, ok := s.cachedAntigravityUsage(6, tokenHash, true); ok || usage != nil {
		t.Fatalf("a forced query must skip the cache")
	}
}

func TestCachedAntigravityUsage_ExpiredOrMissing(t *testing.T) {
	s := &AccountUsageService{cache: NewUsageCache()}
	if _, ok := s.cachedAntigravityUsage(7, [sha256.Size]byte{}, false); ok {
		t.Fatalf("missing entry must miss")
	}
	s.cache.antigravityCache.Store(int64(7), &antigravityUsageCache{usageInfo: &UsageInfo{}, timestamp: time.Now().Add(-time.Hour)})
	if _, ok := s.cachedAntigravityUsage(7, [sha256.Size]byte{}, false); ok {
		t.Fatalf("expired entry must miss")
	}
}
