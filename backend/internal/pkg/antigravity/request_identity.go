package antigravity

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"time"
)

// 2.37.0 Hub language server 的生成请求标识（实抓）：
//
//	requestId = "agent/<cascadeId>/<unix 毫秒>/<trajectoryId>/<步号>"
//	request.sessionId = 有符号 int64 十进制（如 "7604517183196517753" 或 "-7725410934693898917"），
//	                    同一进程的所有对话共用
//
// cascadeId 与 trajectoryId 是同一对话内稳定的 UUIDv4，步号从 1 起、每轮用户消息加 2（1、3、5…）。
// 网关没有真实的 cascade，按「会话 + 首条用户消息」确定性派生，让同一对话的多轮请求保持同一组 ID。

// BuildAgentRequestID 构造与官方客户端同形的 requestId。userTurns 为本次请求里用户消息的条数。
func BuildAgentRequestID(conversationKey string, userTurns int, now time.Time) string {
	if userTurns < 1 {
		userTurns = 1
	}
	step := 2*userTurns - 1
	return "agent/" + stableUUIDv4(conversationKey+"\x00cascade") + "/" +
		strconv.FormatInt(now.UnixMilli(), 10) + "/" +
		stableUUIDv4(conversationKey+"\x00trajectory") + "/" + strconv.Itoa(step)
}

// stableUUIDv4 把任意种子映射成格式合法的 UUIDv4（版本位 4、变体位 10）。
func stableUUIDv4(seed string) string {
	sum := sha256.Sum256([]byte("antigravity-request-identity:v1:" + seed))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
