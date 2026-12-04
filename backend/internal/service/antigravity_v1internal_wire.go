package service

import "github.com/gin-gonic/gin"

// Antigravity 原生客户端（Antigravity App / agy CLI / 兼容 cloudcode-pa 的工具）直接调用
// v1internal:streamGenerateContent，请求和响应都包了一层：
//
//	请求：{"model": "...", "project": "...", "request": {<Gemini generateContent body>}, ...}
//	响应：每个 SSE data 帧（或非流式 JSON）都是 {"response": {<GenerateContentResponse>}}
//
// 网关入口把请求解包成 Gemini 原生格式后复用 /v1beta 的调度、计费与转发链路；
// 这里的标记让响应写出阶段重新包回 v1internal 线格式。
const antigravityV1InternalWireContextKey = "antigravity_v1internal_wire"

// MarkAntigravityV1InternalWire 标记当前请求来自 v1internal 原生入口。
func MarkAntigravityV1InternalWire(c *gin.Context) {
	if c != nil {
		c.Set(antigravityV1InternalWireContextKey, true)
	}
}

// IsAntigravityV1InternalWire 报告当前请求是否需要按 v1internal 线格式写回响应。
func IsAntigravityV1InternalWire(c *gin.Context) bool {
	if c == nil {
		return false
	}
	v, ok := c.Get(antigravityV1InternalWireContextKey)
	if !ok {
		return false
	}
	b, _ := v.(bool)
	return b
}

// wrapAntigravityV1InternalResponse 把 GenerateContentResponse JSON 包成 {"response": ...}。
// 只包装网关自己的解包结果，不回传上游外层的 traceId / metadata 等字段。
func wrapAntigravityV1InternalResponse(inner []byte) []byte {
	out := make([]byte, 0, len(inner)+len(`{"response":}`))
	out = append(out, `{"response":`...)
	out = append(out, inner...)
	return append(out, '}')
}
