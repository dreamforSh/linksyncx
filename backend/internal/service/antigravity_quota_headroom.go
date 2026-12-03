package service

import (
	"strings"
	"sync"
	"time"
)

// Antigravity 额度余量感知选号。
//
// 额度查询（fetchAvailableModels / retrieveUserQuotaSummary）成功后，把每个配额分组的剩余比例与重置时间
// 记进进程内快照；负载感知选号在同优先级里优先额度充足的 Antigravity 账号，向 Codex 按 5h/7d 用量
// 自动避让（shouldAutoPauseOpenAIAccountByQuota）与额度余量加权（openAIQuotaHeadroomFactor）看齐。
// 这里只做「软」偏好：从不把所有候选排除，也不清理已有粘性绑定——真正打满时仍由 429 → 模型冷却兜底。
const (
	// antigravityQuotaHeadroomMaxAge 与 Codex 一致：超过 2 小时的快照不再参与调度判断。
	antigravityQuotaHeadroomMaxAge = 2 * time.Hour
	// antigravityQuotaHeadroomLow 以下视为几乎耗尽（剩余 < 5%）。
	antigravityQuotaHeadroomLow = 0.05
	// antigravityQuotaHeadroomTight 以下视为偏紧（剩余 < 30%）。
	antigravityQuotaHeadroomTight = 0.30
)

type antigravityQuotaHeadroomGroup struct {
	family    string
	models    []string
	remaining float64
	resetAt   time.Time
}

type antigravityQuotaHeadroomSnapshot struct {
	observedAt time.Time
	groups     []antigravityQuotaHeadroomGroup
}

// antigravityQuotaHeadroomRegistry: accountID -> *antigravityQuotaHeadroomSnapshot。
var antigravityQuotaHeadroomRegistry sync.Map

// recordAntigravityQuotaHeadroom 记录一次成功的额度查询结果；没有可用分组时清掉旧快照。
func recordAntigravityQuotaHeadroom(accountID int64, info *UsageInfo, now time.Time) {
	if accountID <= 0 || info == nil {
		return
	}
	if info.IsForbidden || info.NeedsReauth || info.Error != "" {
		return
	}
	groups := make([]antigravityQuotaHeadroomGroup, 0, len(info.AntigravityQuotaGroups))
	for _, group := range info.AntigravityQuotaGroups {
		remaining := group.RemainingFraction
		if remaining < 0 {
			remaining = 0
		}
		entry := antigravityQuotaHeadroomGroup{
			family:    antigravityQuotaFamily(group.Label, group.Models),
			models:    normalizeAntigravityHeadroomModels(group.Models),
			remaining: remaining,
		}
		if reset, err := time.Parse(time.RFC3339, strings.TrimSpace(group.ResetTime)); err == nil {
			entry.resetAt = reset
		}
		groups = append(groups, entry)
	}
	if len(groups) == 0 {
		antigravityQuotaHeadroomRegistry.Delete(accountID)
		return
	}
	snap := &antigravityQuotaHeadroomSnapshot{observedAt: now, groups: groups}
	antigravityQuotaHeadroomRegistry.Store(accountID, snap)
	// 写入 Redis 供其它实例拉取（后台刷新服务未启动时为空操作）。
	publishAntigravityQuotaHeadroom(accountID, snap)
}

func normalizeAntigravityHeadroomModels(models []string) []string {
	out := make([]string, 0, len(models))
	for _, model := range models {
		if model = strings.ToLower(strings.TrimSpace(model)); model != "" {
			out = append(out, model)
		}
	}
	return out
}

// antigravityQuotaFamily 把分组 / 模型归到配额族：Gemini Argon 单独计量，Claude 与 GPT 共用第三方配额。
func antigravityQuotaFamily(label string, models []string) string {
	if family := antigravityModelQuotaFamily(label); family != "" {
		return family
	}
	families := make(map[string]struct{}, 2)
	for _, model := range models {
		if family := antigravityModelQuotaFamily(model); family != "" {
			families[family] = struct{}{}
		}
	}
	if len(families) == 1 {
		for family := range families {
			return family
		}
	}
	return ""
}

func antigravityModelQuotaFamily(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case lower == "":
		return ""
	case strings.Contains(lower, "argon"):
		return "argon"
	case strings.Contains(lower, "claude"), strings.Contains(lower, "gpt"), strings.Contains(lower, "opus"),
		strings.Contains(lower, "sonnet"), lower == "3p":
		return "third_party"
	case strings.Contains(lower, "gemini"):
		return "gemini"
	default:
		return ""
	}
}

// antigravityQuotaHeadroomFor 返回账号对某模型的已知剩余比例。
// 先找成员里精确包含该模型（或以其为前缀的变体，如 -thinking）的分组，再退回同配额族；
// 重置时间已过的分组视为已恢复满额。快照缺失、过期或无法匹配时 known=false。
func antigravityQuotaHeadroomFor(accountID int64, model string, now time.Time) (remaining float64, known bool) {
	value, ok := antigravityQuotaHeadroomRegistry.Load(accountID)
	if !ok {
		return 0, false
	}
	snapshot, ok := value.(*antigravityQuotaHeadroomSnapshot)
	if !ok || snapshot == nil || now.Sub(snapshot.observedAt) > antigravityQuotaHeadroomMaxAge {
		return 0, false
	}
	model = strings.ToLower(strings.TrimSpace(model))
	matched := matchAntigravityHeadroomGroups(snapshot.groups, func(group antigravityQuotaHeadroomGroup) bool {
		for _, member := range group.models {
			if model != "" && (member == model || strings.HasPrefix(member, model+"-") || strings.HasPrefix(model, member+"-")) {
				return true
			}
		}
		return false
	})
	if len(matched) == 0 {
		family := antigravityModelQuotaFamily(model)
		if family == "" {
			return 0, false
		}
		matched = matchAntigravityHeadroomGroups(snapshot.groups, func(group antigravityQuotaHeadroomGroup) bool {
			return group.family == family
		})
	}
	if len(matched) == 0 {
		return 0, false
	}
	remaining = 1
	for _, group := range matched {
		value := group.remaining
		if !group.resetAt.IsZero() && !now.Before(group.resetAt) {
			value = 1
		}
		if value < remaining {
			remaining = value
		}
	}
	return remaining, true
}

func matchAntigravityHeadroomGroups(groups []antigravityQuotaHeadroomGroup, match func(antigravityQuotaHeadroomGroup) bool) []antigravityQuotaHeadroomGroup {
	var out []antigravityQuotaHeadroomGroup
	for _, group := range groups {
		if match(group) {
			out = append(out, group)
		}
	}
	return out
}

// antigravityQuotaHeadroomTier: 0 = 充足或未知，1 = 偏紧，2 = 几乎耗尽。非 Antigravity 账号恒为 0。
func antigravityQuotaHeadroomTier(account *Account, model string, now time.Time) int {
	if account == nil || account.Platform != PlatformAntigravity {
		return 0
	}
	remaining, known := antigravityQuotaHeadroomFor(account.ID, model, now)
	switch {
	case !known:
		return 0
	case remaining < antigravityQuotaHeadroomLow:
		return 2
	case remaining < antigravityQuotaHeadroomTight:
		return 1
	default:
		return 0
	}
}

// filterByAntigravityQuotaHeadroom 在同优先级候选里保留额度档位最好的一档（充足/未知 > 偏紧 > 几乎耗尽）。
// 所有候选同档时原样返回，不影响非 Antigravity 账号之间的后续负载率 / LRU 选择。
func filterByAntigravityQuotaHeadroom(accounts []accountWithLoad, model string, now time.Time) []accountWithLoad {
	if len(accounts) <= 1 {
		return accounts
	}
	best := 3
	tiers := make([]int, len(accounts))
	for i, acc := range accounts {
		tiers[i] = antigravityQuotaHeadroomTier(acc.account, model, now)
		if tiers[i] < best {
			best = tiers[i]
		}
	}
	result := make([]accountWithLoad, 0, len(accounts))
	for i, acc := range accounts {
		if tiers[i] == best {
			result = append(result, acc)
		}
	}
	if len(result) == 0 || len(result) == len(accounts) {
		return accounts
	}
	return result
}
