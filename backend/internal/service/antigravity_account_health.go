package service

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"math/rand/v2"
	"sort"
)

// Antigravity 账号健康度：对齐 Codex 调度器（openai_account_scheduler.go）的运行时统计与评分。
//
//   - 统计：每次转发结束上报成功 / 失败与首字延迟，按 EWMA（alpha=0.2）累计错误率与 TTFT，
//     复用 Codex 的 openAIAccountRuntimeStats；
//   - 选号：同优先级、额度档位相同的 Antigravity 候选按「错误率、TTFT、负载」打分，在 top-K 里加权随机，
//     没有任何统计时保持原来的 LRU；
//   - 粘性逃逸：绑定账号的错误率或 TTFT 越过阈值时提前清掉粘性绑定，让会话迁到健康账号
//     （默认值与 Codex 的 sticky_escape 一致：错误率 0.5、TTFT 15s）。
const (
	antigravityStickyEscapeErrorRate = 0.5
	antigravityStickyEscapeTTFTMs    = 15000.0
	antigravityHealthTopK            = 3
	antigravityHealthErrorWeight     = 1.0
	antigravityHealthTTFTWeight      = 0.5
	antigravityHealthLoadWeight      = 0.7
)

var antigravityRuntimeStats = newOpenAIAccountRuntimeStats()

// reportAntigravityForwardOutcome 记录一次 Antigravity 转发结果。客户端主动断开不计入，
// 其余错误（上游 4xx/5xx、传输失败、空响应等）都按失败计。
func reportAntigravityForwardOutcome(ctx context.Context, account *Account, result *ForwardResult, err error) {
	if account == nil || account.Platform != PlatformAntigravity || account.ID <= 0 {
		return
	}
	if err == nil {
		var firstTokenMs *int
		if result != nil {
			firstTokenMs = result.FirstTokenMs
		}
		antigravityRuntimeStats.report(account.ID, true, firstTokenMs)
		return
	}
	if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
		return
	}
	antigravityRuntimeStats.report(account.ID, false, nil)
}

// antigravityStickyEscapeReason 返回绑定账号应被逃逸的原因（"error_rate" / "ttft"），健康时返回空串。
func antigravityStickyEscapeReason(account *Account) string {
	if account == nil || account.Platform != PlatformAntigravity {
		return ""
	}
	errorRate, ttft, hasTTFT := antigravityRuntimeStats.snapshot(account.ID)
	if hasTTFT && ttft > antigravityStickyEscapeTTFTMs {
		return "ttft"
	}
	if errorRate > antigravityStickyEscapeErrorRate {
		return "error_rate"
	}
	return ""
}

// logAntigravityStickyEscape 记录一次粘性逃逸，便于排查会话为何迁移。
func logAntigravityStickyEscape(account *Account, reason, session string) {
	errorRate, ttft, _ := antigravityRuntimeStats.snapshot(account.ID)
	slog.Info("antigravity_sticky_escape",
		"account_id", account.ID,
		"reason", reason,
		"error_rate", errorRate,
		"ttft_ms", ttft,
		"session", session,
	)
}

type antigravityHealthCandidate struct {
	index int
	score float64
}

// antigravityHealthScore: 越大越好。错误率与 TTFT（相对逃逸阈值归一化）扣分，空闲负载加分。
func antigravityHealthScore(acc accountWithLoad) (score float64, hasStats bool) {
	errorRate, ttft, hasTTFT := antigravityRuntimeStats.snapshot(acc.account.ID)
	_, known := antigravityRuntimeStats.accounts.Load(acc.account.ID)
	ttftPenalty := 0.0
	if hasTTFT {
		ttftPenalty = math.Min(ttft/antigravityStickyEscapeTTFTMs, 1)
	}
	loadRate := 0.0
	if acc.loadInfo != nil {
		loadRate = clamp01(float64(acc.loadInfo.LoadRate) / 100)
	}
	score = 1 - antigravityHealthErrorWeight*errorRate - antigravityHealthTTFTWeight*ttftPenalty +
		antigravityHealthLoadWeight*(1-loadRate)
	return score, known
}

// selectByAntigravityHealth 在全部为 Antigravity 的候选里按健康分取 top-K 加权随机；
// 候选里混有其它平台、或没有任何运行时统计时返回 nil，由调用方回退 LRU。
func selectByAntigravityHealth(accounts []accountWithLoad) *accountWithLoad {
	if len(accounts) <= 1 {
		return nil
	}
	scored := make([]antigravityHealthCandidate, 0, len(accounts))
	anyStats := false
	for i, acc := range accounts {
		if acc.account == nil || acc.account.Platform != PlatformAntigravity {
			return nil
		}
		score, known := antigravityHealthScore(acc)
		anyStats = anyStats || known
		scored = append(scored, antigravityHealthCandidate{index: i, score: score})
	}
	if !anyStats {
		return nil
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
	if len(scored) > antigravityHealthTopK {
		scored = scored[:antigravityHealthTopK]
	}
	// 分数整体平移到正区间后按比例抽样：最优候选概率最高，但不独占流量。
	minScore := scored[len(scored)-1].score
	total := 0.0
	weights := make([]float64, len(scored))
	for i, c := range scored {
		weights[i] = c.score - minScore + 0.1
		total += weights[i]
	}
	roll := rand.Float64() * total
	for i, c := range scored {
		if roll < weights[i] {
			return &accounts[c.index]
		}
		roll -= weights[i]
	}
	return &accounts[scored[0].index]
}

// filterOutUnhealthyAntigravity 在同优先级候选里剔除持续不健康（越过粘性逃逸阈值）的 Antigravity 账号，
// 混合分组（Antigravity 与其它平台同组）也适用；剔除后为空时保持原集合，不会因此无号可选。
func filterOutUnhealthyAntigravity(accounts []accountWithLoad) []accountWithLoad {
	if len(accounts) <= 1 {
		return accounts
	}
	healthy := make([]accountWithLoad, 0, len(accounts))
	for _, acc := range accounts {
		if antigravityStickyEscapeReason(acc.account) == "" {
			healthy = append(healthy, acc)
		}
	}
	if len(healthy) == 0 || len(healthy) == len(accounts) {
		return accounts
	}
	return healthy
}
