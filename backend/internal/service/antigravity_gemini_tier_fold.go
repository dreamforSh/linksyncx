package service

import (
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
)

// antigravityGeminiTierBase 返回带思考档位后缀的反重力模型（gemini-4-neon-xhigh）对应的裸模型名。
// 档位后缀（-minimal/-low/-medium/-high/-xhigh/-max）只表达思考强度，由请求里的
// reasoning_effort / output_config.effort / thinkingConfig 选择上游变体；
// "-tiered" 是独立模型族（gemini-4-hydrogen-tiered-high 的族名），不当作档位折叠。
func antigravityGeminiTierBase(modelID string) (string, bool) {
	variant, ok := antigravity.SplitThinkingVariant(modelID)
	if !ok || variant.Effort == "tiered" || strings.TrimSpace(variant.BaseModel) == "" {
		return "", false
	}
	return variant.BaseModel, true
}

// antigravityWhitelistAllowsTierAlias 白名单只列裸模型（gemini-4-hydrogen）时，
// 兼容客户端继续使用带档位后缀的写法（gemini-4-hydrogen-xhigh）：后缀只是思考强度。
func antigravityWhitelistAllowsTierAlias(whitelist map[string]string, requestedModel string) bool {
	if len(whitelist) == 0 {
		return false
	}
	base, ok := antigravityGeminiTierBase(strings.TrimPrefix(strings.TrimSpace(requestedModel), "models/"))
	return ok && mappingSupportsRequestedModel(whitelist, base)
}

// antigravityWhitelistAllowsBareAlias 是上一条的反向：白名单只列了带档位的变体
// （同步过旧目录、或手工添加 gemini-4-carbon-high），而客户端按模型列表请求裸模型名。
// 档位只是思考强度，因此白名单里存在任一档位变体就视为支持该裸模型。
func antigravityWhitelistAllowsBareAlias(whitelist map[string]string, requestedModel string) bool {
	_, ok := whitelistedAntigravityTierVariant(whitelist, nil, requestedModel, "")
	return ok
}

// whitelistedAntigravityTierVariant 为裸模型名挑一个"白名单里有、且上游确实存在"的档位变体。
// observed 为空表示尚未同步上游目录，此时只按白名单挑。preferred 为目标档位，按
// GeminiThinkingVariantFallbackOrder 就近回退。
func whitelistedAntigravityTierVariant(whitelist map[string]string, observed []string, requestedModel, preferred string) (string, bool) {
	bare := strings.TrimPrefix(strings.TrimSpace(requestedModel), "models/")
	if len(whitelist) == 0 || bare == "" || (!isAntigravityGeminiModel(bare) && !antigravity.IsClaudeThinkingTierBase(bare)) {
		return "", false
	}
	for _, suffix := range geminiThinkingVariantOrder(preferred) {
		candidate := bare + "-" + suffix
		target, ok := whitelist[candidate]
		if !ok || strings.TrimSpace(target) == "" {
			continue
		}
		if len(observed) > 0 && !slices.Contains(observed, target) {
			continue
		}
		return target, true
	}
	return "", false
}

// foldAntigravityGeminiTierModels 把上游目录里的思考档位变体折叠成裸模型名，供白名单同步使用：
// 白名单只需要列模型，思考档位由请求参数拆分选择（账号仍保存完整的上游目录快照用于解析变体）。
// 返回折叠后的模型列表、被折叠掉的变体 ID，以及按折叠后 ID 组织的元数据。
func foldAntigravityGeminiTierModels(
	models []string,
	metadata map[string]UpstreamModelMetadata,
) ([]string, []string, map[string]UpstreamModelMetadata) {
	available := make(map[string]struct{}, len(models))
	for _, raw := range models {
		if id := strings.ToLower(strings.TrimSpace(raw)); id != "" {
			available[id] = struct{}{}
		}
	}

	out := make([]string, 0, len(models))
	seen := make(map[string]struct{}, len(models))
	var superseded []string
	var outMeta map[string]UpstreamModelMetadata
	if len(metadata) > 0 {
		outMeta = make(map[string]UpstreamModelMetadata, len(metadata))
	}
	for _, raw := range models {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		target := id
		if base, ok := antigravityGeminiTierBase(id); ok {
			target = base
			superseded = append(superseded, id)
		}
		if _, dup := seen[target]; !dup {
			seen[target] = struct{}{}
			out = append(out, target)
		}

		if _, found := outMeta[target]; outMeta == nil || found {
			continue
		}
		entry, ok := metadata[target]
		if !ok {
			entry, ok = metadata[id]
		}
		if !ok {
			continue
		}
		if target != id || antigravity.IsClaudeThinkingTierBase(target) {
			entry.ID = target
			entry.DisplayName = antigravity.BaseDisplayNameFromThinkingVariant(entry.DisplayName, target)
			entry.DefaultReasoningLevel = ""
			entry.SupportedReasoningLevels = nil
			if levels, def, ok := geminiVariantCodexReasoningLevels(target, available); ok {
				efforts := make([]string, 0, len(levels))
				for _, level := range levels {
					efforts = append(efforts, level.Effort)
				}
				entry.SupportedReasoningLevels = efforts
				entry.DefaultReasoningLevel = def
			}
		}
		outMeta[target] = entry
	}
	return out, superseded, outMeta
}
