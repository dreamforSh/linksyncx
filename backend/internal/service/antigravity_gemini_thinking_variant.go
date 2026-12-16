package service

import (
	"bytes"
	"net/http"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/tidwall/gjson"
)

// Gemini 原生请求（/v1beta/models/{model}:generateContent 等）以及兼容协议请求
// （/v1/chat/completions、/v1/responses、/v1/messages）经 Antigravity 账号转发时，
// 客户端习惯发"裸"模型名（如 gemini-4-argon / gemini-3.8-flash）并用
// generationConfig.thinkingConfig / reasoning_effort / thinking 表达思考深度；
// 而 Antigravity 上游的模型目录往往只提供带后缀的变体（例如只返回 gemini-4-argon-high）。
//
// 这里负责把"模型名"与"思考深度"彻底解耦并双向适配：
//  1. 裸名请求（gemini-4-argon）优先按账号已观测到的上游目录解析到真实存在的变体
//     （例如上游仅有 gemini-4-argon-high 时落到 gemini-4-argon-high），并把客户端
//     请求的思考深度（minimal / low / medium / high）独立透传到 thinkingConfig.thinkingLevel；
//  2. 带其他档位后缀的请求（如 gemini-4-argon-low / -medium / -minimal）若上游实际仅提供
//     gemini-4-argon-high，也会路由到 gemini-4-argon-high 并把对应 thinkingLevel 注入请求体，
//     避免 404 "Requested entity was not found."；
//  3. 显式自定义映射（裸名或变体本身在 credentials.model_mapping 中被重映射）始终优先。

// geminiThinkingTierSuffixes 是 Gemini 模型 ID 上表示思考档位的全部后缀（统一小写）。
// Antigravity 目录除 -low/-medium/-high/-tiered 外还会登记 -xhigh 等档位（如 gemini-4-neon-xhigh），
// 判断“是否已带档位后缀”、出站是否叠加 thinkingLevel、以及用量审计识别档位变体都以此为准。
var geminiThinkingTierSuffixes = []string{"-minimal", "-low", "-medium", "-high", "-xhigh", "-max", "-tiered"}

const (
	geminiThinkingBudgetLowMax    = 1024
	geminiThinkingBudgetMediumMax = 8192
)

// geminiThinkingIntent 表示从请求协议或模型后缀中拆分出来的思考意图。
type geminiThinkingIntent struct {
	Level           string // 上游 thinkingLevel："minimal" | "low" | "medium" | "high"
	Tier            string // 变体选择档位："minimal" | "low" | "medium" | "high" | "xhigh" | "max"
	Disabled        bool
	Explicit        bool // 客户端显式传入了 reasoning_effort / output_config.effort / thinking
	FromModelSuffix bool // 思考档位来源于模型名后缀（如 gemini-4-argon-high）
	Budget          *int // 若由 Claude thinking.budget_tokens 显式提供
}

// geminiThinkingVariantOrder 返回按"就近档位"排序的变体后缀候选（不含前导 "-"）。
// 例如请求 xhigh 而上游只有 -high 时落到 -high；请求 minimal 而上游只有 -low/-medium/-high
// 时落到 -low，而不是直接跳到 -high。
func geminiThinkingVariantOrder(preferred string) []string {
	return antigravity.GeminiThinkingVariantFallbackOrder(preferred)
}

// hasGeminiThinkingVariantSuffix 判断模型名是否已经带了思考深度后缀。
// 已带后缀（包括 -xhigh）的模型名不再参与裸名变体解析，直接走常规映射。
func hasGeminiThinkingVariantSuffix(model string) bool {
	_, ok := trimGeminiThinkingTierSuffix(model)
	return ok
}

// trimGeminiThinkingTierSuffix 去掉 Gemini 模型 ID 末尾的思考档位后缀，返回 (基础模型名, 是否带后缀)。
// 比较不区分大小写，返回的基础模型名保留原始大小写；去掉后缀后为空的名字不视为档位变体。
func trimGeminiThinkingTierSuffix(model string) (string, bool) {
	lower := strings.ToLower(model)
	for _, suffix := range geminiThinkingTierSuffixes {
		if strings.HasSuffix(lower, suffix) && len(model) > len(suffix) {
			return model[:len(model)-len(suffix)], true
		}
	}
	return model, false
}

// geminiThinkingLevelFromBody 从 Gemini 原生请求体零反序列化提取用于挑选上游变体的思考档位
// （minimal/low/medium/high/xhigh/max）。解析失败或未携带 thinkingConfig 时返回 "high"。
func geminiThinkingLevelFromBody(body []byte) string {
	if len(body) == 0 || (!bytes.Contains(body, []byte("thinkingConfig")) && !bytes.Contains(body, []byte("thinking_config"))) {
		return "high"
	}
	if !gjson.ValidBytes(body) {
		return "high"
	}
	tc := gjson.GetBytes(body, "generationConfig.thinkingConfig")
	if !tc.Exists() || !tc.IsObject() {
		tc = gjson.GetBytes(body, "generation_config.thinking_config")
	}
	if !tc.Exists() || !tc.IsObject() {
		return "high"
	}
	levelRes := tc.Get("thinkingLevel")
	if !levelRes.Exists() {
		levelRes = tc.Get("thinking_level")
	}
	if tier, disabled, ok := antigravity.NormalizeGeminiThinkingTier(levelRes.String()); ok {
		if disabled {
			return "low"
		}
		return tier
	}
	budgetRes := tc.Get("thinkingBudget")
	if !budgetRes.Exists() {
		budgetRes = tc.Get("thinking_budget")
	}
	if !budgetRes.Exists() || budgetRes.Type != gjson.Number {
		return "high"
	}
	budget := budgetRes.Float()
	switch {
	case budget < 0:
		return "high" // -1 = 动态思考
	case budget <= geminiThinkingBudgetLowMax:
		return "low" // 含 0（关闭思考）：上游没有"无思考"变体，取最浅档，budget 本身仍原样透传
	case budget <= geminiThinkingBudgetMediumMax:
		return "medium"
	default:
		return "high"
	}
}

// geminiThinkingLevelFromClaudeThinking 用 Claude Messages 协议的 thinking 配置推导档位，
// 阈值与 geminiThinkingLevelFromBody 保持一致，使同一请求无论走 Gemini 原生还是
// Chat Completions / Messages 兼容层都落到同一个上游变体。
func geminiThinkingLevelFromClaudeThinking(thinking *antigravity.ThinkingConfig) string {
	if thinking == nil {
		return "high"
	}
	if strings.EqualFold(strings.TrimSpace(thinking.Type), "disabled") {
		return "low"
	}
	budget := thinking.BudgetTokens
	switch {
	case budget <= 0:
		return "high" // 动态思考 / 未指定预算
	case budget <= geminiThinkingBudgetLowMax:
		return "low"
	case budget <= geminiThinkingBudgetMediumMax:
		return "medium"
	default:
		return "high"
	}
}

// resolveGeminiThinkingIntent 统一从 OpenAI reasoning_effort / Claude output_config.effort /
// Claude thinking / 模型名思考后缀中拆分出目标思考档位。
func resolveGeminiThinkingIntent(
	effort *string,
	thinking *antigravity.ThinkingConfig,
	outputConfig *antigravity.ClaudeOutputConfig,
	requestedModel string,
) geminiThinkingIntent {
	variant, hasVariant := antigravity.SplitThinkingVariant(requestedModel)

	if thinking != nil && strings.EqualFold(strings.TrimSpace(thinking.Type), "disabled") {
		return geminiThinkingIntent{Level: "minimal", Tier: "minimal", Disabled: true, Explicit: true}
	}

	if effort != nil && strings.TrimSpace(*effort) != "" {
		if intent, ok := geminiThinkingIntentFromEffort(*effort); ok {
			return intent
		}
	}

	if outputConfig != nil && strings.TrimSpace(outputConfig.Effort) != "" {
		if intent, ok := geminiThinkingIntentFromEffort(outputConfig.Effort); ok {
			return intent
		}
	}

	if thinking != nil {
		switch strings.ToLower(strings.TrimSpace(thinking.Type)) {
		case "enabled", "adaptive":
			if thinking.BudgetTokens > 0 {
				b := thinking.BudgetTokens
				level := antigravity.GeminiThinkingLevelFromBudget(b)
				return geminiThinkingIntent{
					Level:    level,
					Tier:     level,
					Explicit: true,
					Budget:   &b,
				}
			}
			level, tier := "high", "high"
			if hasVariant && variant.Effort != "tiered" {
				level, tier = variant.ThinkingLevel, variant.Effort
			}
			return geminiThinkingIntent{Level: level, Tier: tier, Explicit: true}
		}
	}

	if hasVariant && variant.Effort != "tiered" {
		return geminiThinkingIntent{
			Level:           variant.ThinkingLevel,
			Tier:            variant.Effort,
			FromModelSuffix: true,
		}
	}

	return geminiThinkingIntent{Level: "high", Tier: "high"}
}

// geminiThinkingIntentFromEffort 把 OpenAI reasoning_effort / Claude output_config.effort
// 拆成两部分：Tier 用于挑选上游变体（保留 xhigh / max），Level 用于上游 thinkingLevel
// （Gemini 只接受 minimal/low/medium/high）。
func geminiThinkingIntentFromEffort(raw string) (geminiThinkingIntent, bool) {
	tier, disabled, ok := antigravity.NormalizeGeminiThinkingTier(raw)
	if !ok {
		return geminiThinkingIntent{}, false
	}
	if disabled {
		return geminiThinkingIntent{Level: "minimal", Tier: "minimal", Disabled: true, Explicit: true}, true
	}
	level, _, _ := antigravity.NormalizeGeminiThinkingLevel(tier)
	return geminiThinkingIntent{Level: level, Tier: tier, Explicit: true}, true
}

func accountHasAntigravityMapping(account *Account) bool {
	switch m := account.Credentials["model_mapping"].(type) {
	case map[string]any:
		return len(m) > 0
	case map[string]string:
		return len(m) > 0
	}
	return false
}

// accountRawModelMappingHasKey 判断 key 是否由用户写在账号 credentials.model_mapping 里
// （而不是 resolveModelMapping 运行时补进来的默认透传条目）。
func accountRawModelMappingHasKey(account *Account, key string) bool {
	if account == nil || account.Credentials == nil {
		return false
	}
	switch raw := account.Credentials["model_mapping"].(type) {
	case map[string]any:
		_, ok := raw[key]
		return ok
	case map[string]string:
		_, ok := raw[key]
		return ok
	}
	return false
}

// resolveGeminiThinkingVariant 为裸 Gemini 模型名或需降级适配的思考变体挑选上游真实存在的模型 ID。
// 返回 (映射后的上游模型名, 是否命中)。未命中时调用方应回退到常规 getMappedModel 流程。
func resolveGeminiThinkingVariant(account *Account, requestedModel string, body []byte) (string, bool) {
	return resolveGeminiThinkingVariantForLevel(account, requestedModel, geminiThinkingLevelFromBody(body))
}

// resolveGeminiThinkingVariantForLevel 是 resolveGeminiThinkingVariant 的协议无关内核：
// 调用方负责按自身协议推导 preferred 档位（Gemini 原生读 generationConfig.thinkingConfig，
// Claude/OpenAI 兼容层读 reasoning_effort / output_config.effort / thinking.budget_tokens），
// 此处优先依据账号已观测到的上游真实模型目录做精确匹配与降级，其次再查账号映射表。
func resolveGeminiThinkingVariantForLevel(account *Account, requestedModel string, preferred string) (string, bool) {
	if account == nil {
		return "", false
	}
	model := strings.TrimSpace(strings.TrimPrefix(requestedModel, "models/"))
	if !strings.HasPrefix(strings.ToLower(model), "gemini-") {
		return resolveClaudeThinkingVariant(account, model, preferred)
	}
	raw := rawAntigravityModelMapping(account)
	// A Gemini-looking alias can select a Claude family. Resolve that
	// family's tier before inspecting the Gemini catalog or suffixes.
	if target, ok := resolveRequestedModelInMapping(raw, model); ok && antigravity.IsClaudeThinkingTierBase(target) {
		return resolveClaudeThinkingVariant(account, model, preferred)
	}
	strictWhitelist := account.antigravityWhitelistEnabled() && len(raw) > 0
	observed, _ := account.AntigravityObservedModelIDs()

	// 若请求本身已经带了思考档位后缀（例如 gemini-4-argon-low / gemini-4-argon-medium），
	// 在没有用户显式自定义改写、且已观测到上游真实目录不包含该后缀但包含同族其他变体
	// （例如上游仅返回 gemini-4-argon-high）时，自动路由到真实存在的上游变体，
	// 思考档位则由调用方通过 generationConfig.thinkingConfig.thinkingLevel 独立适配。
	if variant, hasSuffix := antigravity.SplitGeminiThinkingVariant(model); hasSuffix {
		if strictWhitelist && !antigravityWhitelistAllowsTierAlias(raw, model) {
			if mapped, matched := resolveRequestedModelInMapping(raw, model); matched {
				// A listed tier cannot silently escalate to a different, unlisted one.
				if mapped != model || len(observed) == 0 || slices.Contains(observed, model) {
					return "", false
				}
				if variant.Effort == "tiered" {
					// -tiered is itself a family. Its child tiers are allowed.
					return findObservedGeminiVariant(observed, model, preferred)
				}
				return "", true
			}
			// 白名单只列了档位变体（含 -tiered 族的 -tiered-high/-tiered-xhigh）：
			// 仅在该系列的白名单中挑一个上游真实存在的变体。
			pref := strings.TrimSpace(preferred)
			if pref == "" {
				pref = variant.Effort
			}
			if resolved, ok := whitelistedAntigravityTierVariant(raw, observed, model, pref); ok {
				return resolved, true
			}
			// A tier-only whitelist permits the bare name, not other explicit tiers.
			return "", true
		}
		if len(observed) == 0 || slices.Contains(observed, model) {
			return "", false
		}
		if mapped, matched := resolveRequestedModelInMapping(raw, model); matched && strings.TrimSpace(mapped) != model {
			return "", false
		}
		levelPref := strings.TrimSpace(preferred)
		// 名字本身带后缀、但同时又是一组档位变体的族名（例如上游只有
		// gemini-4-hydrogen-tiered-high / -tiered-xhigh 时的 gemini-4-hydrogen-tiered），
		// 优先在该族内按档位解析，避免被当成 gemini-4-hydrogen 的 "-tiered" 档位。
		if resolved, ok := findObservedGeminiVariant(observed, model, levelPref); ok {
			return resolved, true
		}
		if levelPref == "" {
			levelPref = variant.Effort
		}
		if resolved, ok := findObservedGeminiVariant(observed, variant.BaseModel, levelPref); ok {
			return resolved, true
		}
		return "", false
	}

	mapping := account.GetModelMapping()
	if len(mapping) == 0 {
		return "", false
	}

	// 裸名本身已有用户显式重映射（目标 != 自己）时，始终尊重用户配置。
	// 当用户把裸名写成自映射（例如白名单里选了 gemini-4-argon）时：
	// - 若尚未观测到上游目录，尊重自映射（保持历史行为与测试预期）；
	// - 若已观测到上游目录且上游没有裸名但有同族思考变体（如 gemini-4-argon-high），
	//   则解析到该真实上游变体，避免直接发裸名 404。
	mapped, modelMatched := resolveRequestedModelInMapping(mapping, model)
	if modelMatched {
		if strings.TrimSpace(mapped) != model {
			return "", false
		}
		if accountRawModelMappingHasKey(account, model) {
			if len(observed) == 0 || slices.Contains(observed, model) {
				return "", false
			}
			if resolved, ok := findObservedGeminiVariant(observed, model, preferred); ok {
				return resolved, true
			}
			return "", false
		}
	}

	if strictWhitelist {
		// 白名单只列了带档位的变体（同步过旧目录或手工添加）时，裸模型名按档位
		// 挑一个白名单内、且上游真实存在的变体，而不是直接判定为不支持。
		resolved, ok := whitelistedAntigravityTierVariant(raw, observed, model, preferred)
		// If no allowed tier exists upstream, do not retry the unlisted bare ID.
		return resolved, ok || antigravityWhitelistAllowsBareAlias(raw, model)
	}

	order := geminiThinkingVariantOrder(preferred)

	// 优先以账号实际从上游观测到的真实模型目录为准（覆盖 OAuth / APIKey / Upstream），
	// 防止静态默认表里有 gemini-4-argon-low 而上游实际只有 gemini-4-argon-high 时发错 ID 导致 404。
	if len(observed) > 0 {
		if slices.Contains(observed, model) {
			return model, true
		}
		if resolved, ok := findObservedGeminiVariant(observed, model, preferred); ok {
			return resolved, true
		}
	}

	for _, suffix := range order {
		candidate := model + "-" + suffix
		var (
			variantMapped  string
			variantMatched bool
		)
		if modelMatched {
			// 裸名已在映射表中（含通配符命中的真实裸模型，如 gemini-2.5* → gemini-2.5-flash）：
			// 只认精确的变体键，避免通配符凭空推导出上游不存在的变体。
			variantMapped, variantMatched = mapping[candidate]
		} else {
			variantMapped, variantMatched = resolveRequestedModelInMapping(mapping, candidate)
		}
		if variantMatched && strings.TrimSpace(variantMapped) != "" {
			return variantMapped, true
		}
	}
	return "", false
}

// Claude 5.5 selects effort entirely by model ID. The built-in bare → high
// mapping is a default, whereas an operator's explicit remap is authoritative.
func resolveClaudeThinkingVariant(account *Account, model, preferred string) (string, bool) {
	if account == nil || account.Platform != PlatformAntigravity {
		return "", false
	}
	raw := rawAntigravityModelMapping(account)
	base := model
	alias := false
	if target, matched := resolveRequestedModelInMapping(raw, model); matched && target != model {
		if !antigravity.IsClaudeThinkingTierBase(target) {
			return target, true
		}
		// An explicit alias to a bare family still accepts a per-request effort.
		base, alias = target, true
	}
	variant, suffixed := antigravity.SplitThinkingVariant(model)
	if suffixed && !alias {
		base, preferred = variant.BaseModel, variant.Effort
	}
	if !antigravity.IsClaudeThinkingTierBase(base) {
		return "", false
	}
	observed, _ := account.AntigravityObservedModelIDs()
	if !alias && account.antigravityWhitelistEnabled() && len(raw) != 0 && !mappingSupportsRequestedModel(raw, base) {
		if suffixed && !mappingSupportsRequestedModel(raw, model) {
			return "", true
		}
		target, _ := whitelistedAntigravityTierVariant(raw, observed, base, preferred)
		if suffixed && target != model {
			return "", true
		}
		return target, true
	}
	if target, ok := findObservedGeminiVariant(observed, base, preferred); ok {
		return target, true
	}
	for _, suffix := range geminiThinkingVariantOrder(preferred) {
		candidate := base + "-" + suffix
		if mapped, ok := raw[candidate]; ok && !alias {
			return mapped, true
		}
		if target, ok := domain.DefaultAntigravityModelMapping[candidate]; ok {
			return target, true
		}
	}
	return "", false
}

// API key and upstream Claude relays use the same tier resolution as OAuth.
// Leave non-tiered models on their existing mapping path.
func antigravityClaudeRelayModel(account *Account, model string, effort *string, thinking *antigravity.ThinkingConfig) (string, error) {
	intent := resolveGeminiThinkingIntent(effort, thinking, nil, model)
	resolved, ok := resolveClaudeThinkingVariant(account, model, intent.Tier)
	if !ok {
		resolved = account.GetMappedModel(model)
	}
	if resolved == "" || isAntigravityGeminiModel(resolved) {
		return "", &UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable, Reason: "antigravity_claude_model_unavailable"}
	}
	return resolved, nil
}

func antigravityThinkingFromParsed(parsed *ParsedRequest) *antigravity.ThinkingConfig {
	tc := newJSONBodyView(parsed.Body.Bytes(), parsed.bodyIndex).get("thinking")
	if !tc.IsObject() {
		return nil
	}
	return &antigravity.ThinkingConfig{Type: tc.Get("type").String(), BudgetTokens: int(tc.Get("budget_tokens").Int())}
}

func antigravityClaudeTierEffort(mappedModel string, fallback *string) *string {
	if v, ok := antigravity.SplitThinkingVariant(mappedModel); ok && antigravity.IsClaudeThinkingTierBase(v.BaseModel) {
		return &v.Effort
	}
	return fallback
}

func findObservedGeminiVariant(observed []string, baseModel string, preferred string) (string, bool) {
	if len(observed) == 0 || strings.TrimSpace(baseModel) == "" {
		return "", false
	}
	for _, suffix := range geminiThinkingVariantOrder(preferred) {
		candidate := baseModel + "-" + suffix
		if slices.Contains(observed, candidate) {
			return candidate, true
		}
	}
	if slices.Contains(observed, baseModel) {
		return baseModel, true
	}
	return "", false
}

// applyAntigravityGeminiThinkingConfigToMap 将拆分后的思考配置写入 Gemini 请求体 map。
//   - onlyIfRedirected=false（Chat Completions / Responses 兼容层）：当请求显式表达了思考意图、
//     使用带思考后缀的模型、或目标是 Gemini 4 模型时写入适配后的 thinkingConfig。
//   - onlyIfRedirected=true（Gemini 原生 /v1beta）：保留客户端原生 thinkingConfig，
//     仅当客户端请求了不同档位后缀并被重定向到另一上游变体（如 gemini-4-argon-low -> gemini-4-argon-high）
//     且未在 body 里显式传 thinkingLevel / thinkingBudget 时，补齐对应的 thinkingLevel。
func applyAntigravityGeminiThinkingConfigToMap(
	reqMap map[string]any,
	originalModel string,
	mappedModel string,
	intent geminiThinkingIntent,
	onlyIfRedirected bool,
) {
	if reqMap == nil {
		return
	}
	if onlyIfRedirected && antigravityClaudeTierEffort(mappedModel, nil) != nil {
		// Claude consumes the selected tier through its model ID. Preserve
		// budget and includeThoughts, but do not leak Gemini-only levels.
		for _, genKey := range []string{"generationConfig", "generation_config"} {
			gen, _ := reqMap[genKey].(map[string]any)
			for _, tcKey := range []string{"thinkingConfig", "thinking_config"} {
				if tc, ok := gen[tcKey].(map[string]any); ok {
					delete(tc, "thinkingLevel")
					delete(tc, "thinking_level")
					if len(tc) == 0 {
						delete(gen, tcKey)
					}
				}
			}
		}
		return
	}
	if !isAntigravityGeminiModel(mappedModel) {
		return
	}
	if onlyIfRedirected {
		origClean := strings.TrimSpace(strings.TrimPrefix(originalModel, "models/"))
		mappedClean := strings.TrimSpace(strings.TrimPrefix(mappedModel, "models/"))
		if strings.EqualFold(origClean, mappedClean) {
			return
		}
		variant, hasSuffix := antigravity.SplitGeminiThinkingVariant(origClean)
		if !hasSuffix || variant.ThinkingLevel == "" {
			return
		}
		if geminiRequestMapHasExplicitThinkingConfig(reqMap) {
			return
		}
		setGeminiThinkingConfigOnMap(reqMap, antigravity.BuildGeminiThinkingConfigMap(mappedClean, variant.ThinkingLevel, false, nil, true))
		return
	}

	if !intent.Explicit && !intent.FromModelSuffix && !antigravity.IsGemini4Model(mappedModel) {
		return
	}
	tc := antigravity.BuildGeminiThinkingConfigMap(mappedModel, intent.Level, intent.Disabled, intent.Budget, !intent.Disabled)
	if tc != nil {
		setGeminiThinkingConfigOnMap(reqMap, tc)
	}
}

func geminiRequestMapHasExplicitThinkingConfig(reqMap map[string]any) bool {
	for _, genKey := range []string{"generationConfig", "generation_config"} {
		genCfg, ok := reqMap[genKey].(map[string]any)
		if !ok {
			continue
		}
		for _, tcKey := range []string{"thinkingConfig", "thinking_config"} {
			tc, ok := genCfg[tcKey].(map[string]any)
			if !ok {
				continue
			}
			for _, field := range []string{"thinkingLevel", "thinking_level", "thinkingBudget", "thinking_budget"} {
				if val, exists := tc[field]; exists && val != nil {
					if s, isStr := val.(string); isStr && strings.TrimSpace(s) == "" {
						continue
					}
					return true
				}
			}
		}
	}
	return false
}

func setGeminiThinkingConfigOnMap(reqMap map[string]any, thinkingConfig map[string]any) {
	if reqMap == nil || len(thinkingConfig) == 0 {
		return
	}
	genCfg, ok := reqMap["generationConfig"].(map[string]any)
	if !ok || genCfg == nil {
		genCfg = make(map[string]any)
		reqMap["generationConfig"] = genCfg
	}
	genCfg["thinkingConfig"] = thinkingConfig
}
