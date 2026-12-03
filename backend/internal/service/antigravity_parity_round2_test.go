//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
)

func TestAntigravityEffectiveDeviceProfileDerivesStableDiverseDevices(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seen := map[string]int{}
	for id := int64(1); id <= 400; id++ {
		account := &Account{ID: id, Platform: PlatformAntigravity, Type: AccountTypeOAuth, CreatedAt: created}
		first := account.AntigravityEffectiveDeviceProfile()
		second := account.AntigravityEffectiveDeviceProfile()
		if first != second {
			t.Fatalf("account %d device not stable: %+v vs %+v", id, first, second)
		}
		if _, _, platform := antigravityGoDevice(first.OS, first.Arch); platform == "" {
			t.Fatalf("account %d derived an unofficial device %+v", id, first)
		}
		seen[first.OS+"/"+first.Arch]++
	}
	if len(seen) < 4 {
		t.Fatalf("derived devices are not diverse enough: %v", seen)
	}
	if seen["Windows/x64"] == 400 {
		t.Fatal("every account still presents windows/amd64")
	}
}

func TestAntigravityEffectiveDeviceProfilePrefersPinnedProfile(t *testing.T) {
	account := &Account{ID: 7, Platform: PlatformAntigravity, Type: AccountTypeOAuth, Credentials: map[string]any{
		credKeyDeviceOS: "Linux", credKeyDeviceArch: "arm64",
	}}
	if got := account.AntigravityEffectiveDeviceProfile(); got.OS != "Linux" || got.Arch != "arm64" {
		t.Fatalf("pinned profile ignored: %+v", got)
	}
	apiKey := &Account{ID: 8, Platform: PlatformAntigravity, Type: AccountTypeAPIKey}
	if got := apiKey.AntigravityEffectiveDeviceProfile(); got.OS != "" {
		t.Fatalf("api-key accounts must keep the default device, got %+v", got)
	}
	if got := accountPreferredTLSOS(&Account{ID: 7, Platform: PlatformAntigravity, Type: AccountTypeOAuth, Credentials: map[string]any{
		credKeyDeviceOS: "MacOS", credKeyDeviceArch: "arm64",
	}}); got != "darwin" {
		t.Fatalf("TLS OS should follow the device, got %q", got)
	}
}

func TestAntigravityStickyEscapeAndHealthSelection(t *testing.T) {
	sick := &Account{ID: 920001, Platform: PlatformAntigravity, Type: AccountTypeOAuth}
	healthy := &Account{ID: 920002, Platform: PlatformAntigravity, Type: AccountTypeOAuth}
	t.Cleanup(func() {
		antigravityRuntimeStats.accounts.Delete(sick.ID)
		antigravityRuntimeStats.accounts.Delete(healthy.ID)
	})
	if reason := antigravityStickyEscapeReason(sick); reason != "" {
		t.Fatalf("no stats must not escape, got %q", reason)
	}
	for i := 0; i < 6; i++ {
		reportAntigravityForwardOutcome(context.Background(), sick, nil, errors.New("upstream 503"))
	}
	ttft := 900
	for i := 0; i < 6; i++ {
		reportAntigravityForwardOutcome(context.Background(), healthy, &ForwardResult{FirstTokenMs: &ttft}, nil)
	}
	if reason := antigravityStickyEscapeReason(sick); reason != "error_rate" {
		t.Fatalf("sick account should escape on error rate, got %q", reason)
	}
	if reason := antigravityStickyEscapeReason(healthy); reason != "" {
		t.Fatalf("healthy account must not escape, got %q", reason)
	}

	// 客户端取消不计入失败。
	errorRateBefore, _, _ := antigravityRuntimeStats.snapshot(healthy.ID)
	reportAntigravityForwardOutcome(context.Background(), healthy, nil, context.Canceled)
	if errorRateAfter, _, _ := antigravityRuntimeStats.snapshot(healthy.ID); errorRateAfter != errorRateBefore {
		t.Fatalf("client cancel changed error rate %v -> %v", errorRateBefore, errorRateAfter)
	}

	candidates := []accountWithLoad{
		{account: sick, loadInfo: &AccountLoadInfo{}},
		{account: healthy, loadInfo: &AccountLoadInfo{}},
	}
	healthyWins := 0
	for i := 0; i < 500; i++ {
		if picked := selectByAntigravityHealth(candidates); picked != nil && picked.account.ID == healthy.ID {
			healthyWins++
		}
	}
	if healthyWins < 350 {
		t.Fatalf("healthy account should win most picks, got %d/500", healthyWins)
	}

	// 混有其它平台或没有统计时交回 LRU。
	mixed := []accountWithLoad{{account: healthy, loadInfo: &AccountLoadInfo{}}, {account: &Account{ID: 920003, Platform: PlatformAnthropic}, loadInfo: &AccountLoadInfo{}}}
	if picked := selectByAntigravityHealth(mixed); picked != nil {
		t.Fatal("mixed-platform candidates must fall back to LRU")
	}
	cold := []accountWithLoad{{account: &Account{ID: 920004, Platform: PlatformAntigravity}, loadInfo: &AccountLoadInfo{}}, {account: &Account{ID: 920005, Platform: PlatformAntigravity}, loadInfo: &AccountLoadInfo{}}}
	if picked := selectByAntigravityHealth(cold); picked != nil {
		t.Fatal("candidates without stats must fall back to LRU")
	}
}

func TestAntigravityQuotaHeadroomWireRoundTripAndMerge(t *testing.T) {
	const accountID int64 = 920101
	t.Cleanup(func() { antigravityQuotaHeadroomRegistry.Delete(accountID) })
	observed := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	snap := &antigravityQuotaHeadroomSnapshot{observedAt: observed, groups: []antigravityQuotaHeadroomGroup{
		{family: "gemini", models: []string{"gemini-3-flash"}, remaining: 0.4, resetAt: observed.Add(time.Hour)},
	}}
	payload, err := encodeAntigravityQuotaHeadroom(snap)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := decodeAntigravityQuotaHeadroom(payload)
	if err != nil || len(decoded.groups) != 1 || decoded.groups[0].remaining != 0.4 || !decoded.observedAt.Equal(observed) {
		t.Fatalf("round trip mismatch: %+v err=%v", decoded, err)
	}
	mergeAntigravityQuotaHeadroom(accountID, decoded)
	older := &antigravityQuotaHeadroomSnapshot{observedAt: observed.Add(-time.Hour), groups: []antigravityQuotaHeadroomGroup{{family: "gemini", remaining: 0.9}}}
	mergeAntigravityQuotaHeadroom(accountID, older)
	value, _ := antigravityQuotaHeadroomRegistry.Load(accountID)
	if got := value.(*antigravityQuotaHeadroomSnapshot); got.groups[0].remaining != 0.4 {
		t.Fatalf("an older shared snapshot overwrote a newer local one: %+v", got)
	}
}

type quotaCooldownRepoStub struct {
	AccountRepository
	set     map[string]time.Time
	cleared []string
}

func (r *quotaCooldownRepoStub) SetModelRateLimit(_ context.Context, _ int64, scope string, resetAt time.Time, _ ...string) error {
	if r.set == nil {
		r.set = map[string]time.Time{}
	}
	r.set[scope] = resetAt
	return nil
}

func (r *quotaCooldownRepoStub) ClearModelRateLimit(_ context.Context, _ int64, scope string) error {
	r.cleared = append(r.cleared, scope)
	return nil
}

func TestAntigravityQuotaRefreshCoolsExhaustedGroupsAndClearsRecovered(t *testing.T) {
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	repo := &quotaCooldownRepoStub{}
	svc := &AntigravityQuotaRefreshService{gateway: &AntigravityGatewayService{accountRepo: repo}}
	account := &Account{ID: 920201, Platform: PlatformAntigravity, Type: AccountTypeOAuth, Extra: map[string]any{}}
	// 之前因耗尽写入的 Gemini 冷却：本轮 Gemini 分组已恢复，应被清掉。
	setAccountModelRateLimitSnapshot(account, "gemini-3-flash", now.Add(3*time.Hour), antigravityQuotaExhaustedReason, now)

	reset := now.Add(2 * time.Hour).Format(time.RFC3339)
	svc.applyQuotaCooldowns(context.Background(), account, &UsageInfo{AntigravityQuotaGroups: []AntigravityQuotaGroup{
		{Label: "Claude and GPT models", Models: []string{"claude-sonnet-5-5"}, RemainingFraction: 0, ResetTime: reset},
		{Label: "Gemini Models", Models: []string{"gemini-3-flash"}, RemainingFraction: 0.6, ResetTime: reset},
	}}, now)

	if len(repo.set) == 0 {
		t.Fatal("exhausted group should be cooled down until its reset")
	}
	for scope, until := range repo.set {
		if !until.Equal(now.Add(2 * time.Hour)) {
			t.Fatalf("cooldown %s until %v, want reset time", scope, until)
		}
	}
	if len(repo.cleared) == 0 {
		t.Fatal("recovered group's quota_exhausted cooldown should be cleared")
	}

	// 出错 / 403 的快照不触发任何冷却。
	repo2 := &quotaCooldownRepoStub{}
	svc2 := &AntigravityQuotaRefreshService{gateway: &AntigravityGatewayService{accountRepo: repo2}}
	svc2.applyQuotaCooldowns(context.Background(), account, &UsageInfo{Error: "boom", AntigravityQuotaGroups: []AntigravityQuotaGroup{
		{Label: "Claude", Models: []string{"claude-sonnet-5-5"}, RemainingFraction: 0, ResetTime: reset},
	}}, now)
	if len(repo2.set) != 0 {
		t.Fatalf("errored usage must not cool down accounts: %v", repo2.set)
	}
}

func TestAntigravityQuotaRefreshInterval(t *testing.T) {
	if got := antigravityQuotaRefreshInterval(nil); got != defaultAntigravityQuotaRefresh {
		t.Fatalf("nil config interval = %v", got)
	}
}

func TestFilterOutUnhealthyAntigravityInMixedGroups(t *testing.T) {
	sick := &Account{ID: 920301, Platform: PlatformAntigravity, Type: AccountTypeOAuth}
	t.Cleanup(func() { antigravityRuntimeStats.accounts.Delete(sick.ID) })
	for i := 0; i < 6; i++ {
		reportAntigravityForwardOutcome(context.Background(), sick, nil, errors.New("upstream 503"))
	}
	claude := &Account{ID: 920302, Platform: PlatformAnthropic, Type: AccountTypeOAuth}
	mixed := []accountWithLoad{{account: sick, loadInfo: &AccountLoadInfo{}}, {account: claude, loadInfo: &AccountLoadInfo{}}}
	got := filterOutUnhealthyAntigravity(mixed)
	if len(got) != 1 || got[0].account.ID != claude.ID {
		t.Fatalf("unhealthy antigravity account should be dropped from a mixed set, got %+v", got)
	}
	if only := filterOutUnhealthyAntigravity(mixed[:1]); len(only) != 1 {
		t.Fatal("a lone candidate must be kept")
	}
}

func TestBuildAgentRequestIdentityLabelsNeedKnownEnum(t *testing.T) {
	antigravity.RecordModelEnums(&antigravity.FetchAvailableModelsResponse{Models: map[string]antigravity.ModelInfo{
		"claude-sonnet-5-5": {Model: "MODEL_PLACEHOLDER_M535"},
	}})
	now := time.UnixMilli(1796271868745)
	known := antigravity.BuildAgentRequestIdentity("k", 2, "claude-sonnet-5-5", antigravity.ClientProfileApp, now)
	if known.Labels["model_enum"] != "MODEL_PLACEHOLDER_M535" || known.Labels["used_claude"] != "true" ||
		known.Labels["last_step_index"] != "2" || known.Labels["last_execution_id"] == "" ||
		known.Labels["request_id"] != known.Labels["trajectory_id"]+"-1" {
		t.Fatalf("unexpected labels: %+v", known.Labels)
	}
	if unknown := antigravity.BuildAgentRequestIdentity("k", 1, "never-seen-model", "", now); unknown.Labels != nil {
		t.Fatalf("labels must be omitted without a known model enum, got %+v", unknown.Labels)
	}
}
