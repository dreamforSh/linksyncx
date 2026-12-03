package antigravity

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 生成请求标识（2.37.0 Hub 与 agy 1.5.23 CLI 实抓，形态相同）：
//
//	requestId = "agent/<cascadeId>/<unix 毫秒>/<trajectoryId>/<步号>"
//	request.sessionId = 有符号 int64 十进制（如 "7604517183196517753" 或 "-7725410934693898917"），
//	                    同一进程的所有对话共用
//
// cascadeId 与 trajectoryId 是同一对话内稳定的 UUIDv4，步号从 1 起、每轮用户消息加 2（1、3、5…）。
// 网关没有真实的 cascade，按「会话 + 首条用户消息」确定性派生，让同一对话的多轮请求保持同一组 ID。

// BuildAgentRequestID 构造与官方客户端同形的 requestId。userTurns 为本次请求里用户消息的条数。
func BuildAgentRequestID(conversationKey string, userTurns int, now time.Time) string {
	return BuildAgentRequestIdentity(conversationKey, userTurns, "", "", now).RequestID
}

// stableUUIDv4 把任意种子映射成格式合法的 UUIDv4（版本位 4、变体位 10）。
func stableUUIDv4(seed string) string {
	sum := sha256.Sum256([]byte("antigravity-request-identity:v1:" + seed))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// AgentRequestIdentity 是一次生成请求的官方同形标识：requestId 与 request.labels。
type AgentRequestIdentity struct {
	RequestID string
	// Labels 只在已知模型占位枚举时生成；未知时为 nil（不发 labels，避免伪造错误的 model_enum）。
	Labels map[string]string
}

// BuildAgentRequestIdentity 按对话确定性派生 requestId 与 labels（2.37.0 Hub / agy 1.5.23 实抓字段）：
//
//	cascade_id / root_cascade_id / trajectory_id、last_step_index（= 步号 - 1）、
//	request_id（= trajectory_id + "-" + 轮次序号）、model_enum、trajectory_source（按客户端形态）、
//	used_claude / used_claude_conservative / used_non_gemini_model，以及从第二轮起的 last_execution_id。
func BuildAgentRequestIdentity(conversationKey string, userTurns int, model, clientProfile string, now time.Time) AgentRequestIdentity {
	if userTurns < 1 {
		userTurns = 1
	}
	step := 2*userTurns - 1
	cascadeID := stableUUIDv4(conversationKey + "\x00cascade")
	trajectoryID := stableUUIDv4(conversationKey + "\x00trajectory")
	identity := AgentRequestIdentity{
		RequestID: "agent/" + cascadeID + "/" + strconv.FormatInt(now.UnixMilli(), 10) + "/" + trajectoryID + "/" + strconv.Itoa(step),
	}
	modelEnum := ModelEnumFor(model)
	if modelEnum == "" {
		return identity
	}
	claude := strconv.FormatBool(isClaudeModelName(model))
	nonGemini := strconv.FormatBool(!isGeminiModelName(model))
	labels := map[string]string{
		"cascade_id":               cascadeID,
		"last_step_index":          strconv.Itoa(step - 1),
		"model_enum":               modelEnum,
		"request_id":               trajectoryID + "-" + strconv.Itoa(userTurns-1),
		"root_cascade_id":          cascadeID,
		"trajectory_id":            trajectoryID,
		"trajectory_source":        trajectorySourceFor(clientProfile),
		"used_claude":              claude,
		"used_claude_conservative": claude,
		"used_non_gemini_model":    nonGemini,
	}
	if userTurns > 1 {
		labels["last_execution_id"] = stableUUIDv4(conversationKey + "\x00execution\x00" + strconv.Itoa(userTurns-1))
	}
	identity.Labels = labels
	return identity
}

func isClaudeModelName(model string) bool {
	return strings.Contains(strings.ToLower(model), "claude")
}

func isGeminiModelName(model string) bool {
	return strings.Contains(strings.ToLower(model), "gemini")
}

// modelEnums: 上游模型 ID → 官方客户端占位枚举，来自 fetchAvailableModels 的 model 字段（全局一致）。
var modelEnums sync.Map

// RecordModelEnums 记录 fetchAvailableModels 返回的模型占位枚举。
func RecordModelEnums(resp *FetchAvailableModelsResponse) {
	if resp == nil {
		return
	}
	for id, info := range resp.Models {
		id = strings.TrimSpace(id)
		enum := strings.TrimSpace(info.Model)
		if id != "" && strings.HasPrefix(enum, "MODEL_") {
			modelEnums.Store(id, enum)
		}
	}
}

// ModelEnumFor 返回模型的占位枚举；未观测到时为空。
func ModelEnumFor(model string) string {
	if v, ok := modelEnums.Load(strings.TrimSpace(model)); ok {
		enum, _ := v.(string)
		return enum
	}
	return ""
}

// ModelEnumSnapshot 返回已观测到的模型占位枚举（用于多实例共享）。
func ModelEnumSnapshot() map[string]string {
	out := map[string]string{}
	modelEnums.Range(func(k, v any) bool {
		id, _ := k.(string)
		enum, _ := v.(string)
		if id != "" && enum != "" {
			out[id] = enum
		}
		return true
	})
	return out
}

// MergeModelEnums 合并其它实例共享来的模型占位枚举。
func MergeModelEnums(enums map[string]string) {
	for id, enum := range enums {
		if strings.TrimSpace(id) != "" && strings.HasPrefix(enum, "MODEL_") {
			modelEnums.Store(strings.TrimSpace(id), enum)
		}
	}
}
