package service

import (
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

// The Responses→Chat bridges restore reasoning_content from a Redis cache keyed
// by reasoning item id, and refresh that cache from the plaintext reasoning a
// client replays. Both happened once per history item on every request, one
// sequential Redis round trip each, all before the upstream call: a long Codex
// conversation paid dozens of round trips per turn in front of the first
// token. A reasoning item's text never changes once streamed, so the gateway
// remembers what it already wrote or read and goes to Redis only for what it
// has not seen.
const (
	// reasoningMemoRefreshInterval is how long a written item counts as fresh
	// in Redis. The Redis TTL is responsesReasoningCacheTTL (7 days), so a
	// rewrite this often keeps the self-heal for a flushed Redis well inside it.
	reasoningMemoRefreshInterval = 30 * time.Minute
	// reasoningMemoMissTTL bounds how long a Redis miss is remembered. Items
	// missing from Redis are mostly encrypted-only history the gateway never
	// saw; another instance can only add them by streaming them, which also
	// fills that instance's memo, so a short negative entry is enough.
	reasoningMemoMissTTL   = 2 * time.Minute
	reasoningMemoMaxBytes  = 64 << 20
	reasoningMemoMaxItems  = 200_000
	reasoningMemoEntryCost = 96 // map entry, key header and timestamps
	// reasoningRefreshMaxInFlight bounds the background refresh goroutines; a
	// refresh that finds no slot is dropped (it is only a TTL refresh).
	reasoningRefreshMaxInFlight = 32
)

type reasoningMemoEntry struct {
	content string
	// writtenAt is when this instance last wrote content to Redis; zero when
	// the entry came from a read.
	writtenAt time.Time
	// missUntil marks a remembered Redis miss (content is empty).
	missUntil time.Time
}

type reasoningContentMemo struct {
	mu      sync.Mutex
	entries map[string]reasoningMemoEntry
	bytes   int
}

func newReasoningContentMemo() *reasoningContentMemo {
	return &reasoningContentMemo{entries: make(map[string]reasoningMemoEntry)}
}

// lookup reports the remembered content for id. found=false means Redis must
// be asked; found=true with "" is a remembered miss.
func (m *reasoningContentMemo) lookup(id string, now time.Time) (content string, found bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.entries[id]
	if !ok {
		return "", false
	}
	if entry.content != "" {
		return entry.content, true
	}
	if now.Before(entry.missUntil) {
		return "", true
	}
	m.removeLocked(id, entry)
	return "", false
}

// needsWrite reports whether content for id must be written to Redis: it was
// never written by this instance, was written with other content, or was
// written longer ago than reasoningMemoRefreshInterval.
func (m *reasoningContentMemo) needsWrite(id, content string, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.entries[id]
	return !ok || entry.content != content || entry.writtenAt.IsZero() ||
		now.Sub(entry.writtenAt) >= reasoningMemoRefreshInterval
}

func (m *reasoningContentMemo) noteWritten(id, content string, now time.Time) {
	m.store(id, reasoningMemoEntry{content: content, writtenAt: now})
}

func (m *reasoningContentMemo) noteRead(id, content string) {
	m.mu.Lock()
	entry, ok := m.entries[id]
	m.mu.Unlock()
	if ok && entry.content == content {
		return // keep writtenAt
	}
	m.store(id, reasoningMemoEntry{content: content})
}

func (m *reasoningContentMemo) noteMiss(id string, now time.Time) {
	m.store(id, reasoningMemoEntry{missUntil: now.Add(reasoningMemoMissTTL)})
}

func (m *reasoningContentMemo) store(id string, entry reasoningMemoEntry) {
	cost := len(id) + len(entry.content) + reasoningMemoEntryCost
	if cost > reasoningMemoMaxBytes/16 {
		return // a single huge item would only churn the memo
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.entries[id]; ok {
		m.removeLocked(id, old)
	}
	for (m.bytes+cost > reasoningMemoMaxBytes || len(m.entries) >= reasoningMemoMaxItems) && len(m.entries) > 0 {
		// Map iteration order is random, which makes this a random eviction:
		// cheap, and fair enough for entries that are all equally cheap to
		// fetch again from Redis.
		for key, victim := range m.entries {
			m.removeLocked(key, victim)
			break
		}
	}
	m.entries[id] = entry
	m.bytes += cost
}

func (m *reasoningContentMemo) removeLocked(id string, entry reasoningMemoEntry) {
	delete(m.entries, id)
	m.bytes -= len(id) + len(entry.content) + reasoningMemoEntryCost
}

func (s *OpenAIGatewayService) reasoningMemo() *reasoningContentMemo {
	s.reasoningMemoOnce.Do(func() {
		s.reasoningMemoState = newReasoningContentMemo()
		s.reasoningRefreshSlots = make(chan struct{}, reasoningRefreshMaxInFlight)
	})
	return s.reasoningMemoState
}

// reasoningItem is one plaintext reasoning item replayed in a request.
type reasoningItem struct {
	id, text string
}

// refreshReasoningItemsAsync writes the replayed reasoning items this instance
// has not written recently, off the request path. The write is only a TTL
// refresh and self-heal (the request already carries the text), so it must
// not hold up the upstream call, and it is dropped when too many refreshes
// are already running.
func (s *OpenAIGatewayService) refreshReasoningItemsAsync(items []reasoningItem) {
	if s == nil || s.cache == nil || len(items) == 0 {
		return
	}
	memo := s.reasoningMemo()
	now := time.Now()
	// An id replayed twice keeps its last text, as sequential writes would.
	last := make(map[string]string, len(items))
	for _, item := range items {
		last[item.id] = item.text
	}
	pending := items[:0:0]
	for _, item := range items {
		text, ok := last[item.id]
		if !ok || text != item.text {
			continue
		}
		delete(last, item.id)
		if memo.needsWrite(item.id, item.text, now) {
			pending = append(pending, item)
		}
	}
	if len(pending) == 0 {
		return
	}
	select {
	case s.reasoningRefreshSlots <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-s.reasoningRefreshSlots }()
		defer func() {
			if r := recover(); r != nil {
				logger.L().Error("openai responses chat fallback: reasoning refresh panicked", zap.Any("recover", r))
			}
		}()
		for _, item := range pending {
			s.setReasoningContent(item.id, item.text)
		}
	}()
}
