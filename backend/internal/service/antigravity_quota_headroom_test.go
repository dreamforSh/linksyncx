//go:build unit

package service

import (
	"testing"
	"time"
)

func headroomTestUsage(groups ...AntigravityQuotaGroup) *UsageInfo {
	return &UsageInfo{AntigravityQuotaGroups: groups}
}

func TestAntigravityQuotaHeadroomMatchesModelThenFamily(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour).Format(time.RFC3339)
	const accountID int64 = 910001
	t.Cleanup(func() { antigravityQuotaHeadroomRegistry.Delete(accountID) })

	recordAntigravityQuotaHeadroom(accountID, headroomTestUsage(
		AntigravityQuotaGroup{Label: "Claude and GPT models", Models: []string{"claude-opus-4-8-thinking", "gpt-oss-120b"}, RemainingFraction: 0.02, ResetTime: reset, Window: "5h"},
		AntigravityQuotaGroup{Label: "Gemini Models", Models: []string{"gemini-3.1-pro-high", "gemini-3-flash"}, RemainingFraction: 0.8, ResetTime: reset, Window: "5h"},
	), now)

	if remaining, known := antigravityQuotaHeadroomFor(accountID, "claude-opus-4-8", now); !known || remaining != 0.02 {
		t.Fatalf("claude headroom = %v/%v, want 0.02 via -thinking variant", remaining, known)
	}
	// claude-sonnet 不在成员列表里，按配额族归到 Claude/GPT 分组。
	if remaining, known := antigravityQuotaHeadroomFor(accountID, "claude-sonnet-5-5", now); !known || remaining != 0.02 {
		t.Fatalf("claude family headroom = %v/%v, want 0.02", remaining, known)
	}
	if remaining, known := antigravityQuotaHeadroomFor(accountID, "gemini-3-flash", now); !known || remaining != 0.8 {
		t.Fatalf("gemini headroom = %v/%v, want 0.8", remaining, known)
	}
	if _, known := antigravityQuotaHeadroomFor(accountID, "some-unknown-model", now); known {
		t.Fatal("unknown model must not report a headroom")
	}
	// 重置时间已过：视为恢复满额。
	if remaining, known := antigravityQuotaHeadroomFor(accountID, "claude-opus-4-8", now.Add(90*time.Minute)); !known || remaining != 1 {
		t.Fatalf("after reset headroom = %v/%v, want 1", remaining, known)
	}
	// 快照超过 2 小时不再参与调度。
	if _, known := antigravityQuotaHeadroomFor(accountID, "claude-opus-4-8", now.Add(antigravityQuotaHeadroomMaxAge+time.Minute)); known {
		t.Fatal("stale snapshot must be ignored")
	}
}

func TestRecordAntigravityQuotaHeadroomSkipsErrorsAndClearsEmpty(t *testing.T) {
	now := time.Now()
	const accountID int64 = 910002
	t.Cleanup(func() { antigravityQuotaHeadroomRegistry.Delete(accountID) })

	recordAntigravityQuotaHeadroom(accountID, headroomTestUsage(
		AntigravityQuotaGroup{Label: "Gemini Models", Models: []string{"gemini-3-flash"}, RemainingFraction: 0.5},
	), now)
	recordAntigravityQuotaHeadroom(accountID, &UsageInfo{Error: "boom"}, now)
	if remaining, known := antigravityQuotaHeadroomFor(accountID, "gemini-3-flash", now); !known || remaining != 0.5 {
		t.Fatalf("error usage must not overwrite snapshot, got %v/%v", remaining, known)
	}
	recordAntigravityQuotaHeadroom(accountID, &UsageInfo{}, now)
	if _, known := antigravityQuotaHeadroomFor(accountID, "gemini-3-flash", now); known {
		t.Fatal("successful usage without groups must clear the snapshot")
	}
}

func TestFilterByAntigravityQuotaHeadroomPrefersBestTier(t *testing.T) {
	now := time.Now()
	reset := now.Add(time.Hour).Format(time.RFC3339)
	ids := []int64{910011, 910012, 910013}
	t.Cleanup(func() {
		for _, id := range ids {
			antigravityQuotaHeadroomRegistry.Delete(id)
		}
	})
	record := func(id int64, remaining float64) {
		recordAntigravityQuotaHeadroom(id, headroomTestUsage(
			AntigravityQuotaGroup{Label: "Claude", Models: []string{"claude-opus-4-8"}, RemainingFraction: remaining, ResetTime: reset},
		), now)
	}
	record(910011, 0.01) // 几乎耗尽
	record(910012, 0.2)  // 偏紧
	record(910013, 0.9)  // 充足

	accounts := []accountWithLoad{
		{account: &Account{ID: 910011, Platform: PlatformAntigravity}, loadInfo: &AccountLoadInfo{}},
		{account: &Account{ID: 910012, Platform: PlatformAntigravity}, loadInfo: &AccountLoadInfo{}},
		{account: &Account{ID: 910013, Platform: PlatformAntigravity}, loadInfo: &AccountLoadInfo{}},
	}
	got := filterByAntigravityQuotaHeadroom(accounts, "claude-opus-4-8", now)
	if len(got) != 1 || got[0].account.ID != 910013 {
		t.Fatalf("expected only the account with ample headroom, got %+v", got)
	}

	got = filterByAntigravityQuotaHeadroom(accounts[:2], "claude-opus-4-8", now)
	if len(got) != 1 || got[0].account.ID != 910012 {
		t.Fatalf("expected the tight account over the exhausted one, got %+v", got)
	}

	// 未知额度的账号（无快照 / 非 Antigravity）与充足同档，不会被排除。
	mixed := []accountWithLoad{
		{account: &Account{ID: 910011, Platform: PlatformAntigravity}, loadInfo: &AccountLoadInfo{}},
		{account: &Account{ID: 910099, Platform: PlatformAntigravity}, loadInfo: &AccountLoadInfo{}},
		{account: &Account{ID: 910098, Platform: PlatformAnthropic}, loadInfo: &AccountLoadInfo{}},
	}
	got = filterByAntigravityQuotaHeadroom(mixed, "claude-opus-4-8", now)
	if len(got) != 2 || got[0].account.ID != 910099 || got[1].account.ID != 910098 {
		t.Fatalf("expected unknown-headroom accounts to stay, got %+v", got)
	}

	// 全部同档时原样返回。
	same := accounts[:1]
	if got := filterByAntigravityQuotaHeadroom(same, "claude-opus-4-8", now); len(got) != 1 {
		t.Fatalf("single candidate must be kept, got %+v", got)
	}
}
