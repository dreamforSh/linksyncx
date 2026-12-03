package geminicli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/tidwall/gjson"
)

// Code Assist v1internal:generateContent / streamGenerateContent 请求体，按官方 gemini-cli 0.72.0
// converter.toGenerateContentRequest / toVertexGenerateContentRequest 的字段顺序输出：
//
//	{"model":…,"project":…,"user_prompt_id":…,"request":{
//	   contents, systemInstruction, cachedContent, tools, toolConfig, labels, safetySettings,
//	   generationConfig, session_id}}
//
// 内层字段值按原字节搬运（不经 Unmarshal/Marshal），保留 schema 属性顺序与数值字面量。
// 官方没有的字段排在已知字段之后、session_id 之前，保持原相对顺序。
var codeAssistRequestKeyOrder = [...]string{
	"contents",
	"systemInstruction",
	"cachedContent",
	"tools",
	"toolConfig",
	"labels",
	"safetySettings",
	"generationConfig",
}

const codeAssistSessionIDKey = "session_id"

// CodeAssistIdentity 是一次生成请求的会话标识：
// session_id 为会话 UUID，user_prompt_id 为 `<session_id>########<第几次用户输入>`（交互式 CLI 的形态）。
type CodeAssistIdentity struct {
	SessionID    string
	UserPromptID string
}

// BuildCodeAssistIdentity 按对话确定性派生 session_id / user_prompt_id。
// seed 应区分账号与对话（调用方传入账号 ID）；对话键取首条用户文本与系统提示前缀，
// 第几次用户输入取 contents 中不含 functionResponse 的 user 轮数。
func BuildCodeAssistIdentity(seed string, inner []byte) CodeAssistIdentity {
	key, prompts := codeAssistConversationKey(inner)
	sessionID := stableSessionUUID(seed + "\x00" + key)
	return CodeAssistIdentity{
		SessionID:    sessionID,
		UserPromptID: sessionID + "########" + strconv.Itoa(prompts),
	}
}

func codeAssistConversationKey(inner []byte) (string, int) {
	var b []byte
	if sys := gjson.GetBytes(inner, "systemInstruction.parts.0.text"); sys.Exists() {
		s := sys.String()
		if len(s) > 512 {
			s = s[:512]
		}
		b = append(b, s...)
	}
	b = append(b, 0)
	prompts := 0
	firstSeen := false
	gjson.GetBytes(inner, "contents").ForEach(func(_, content gjson.Result) bool {
		role := content.Get("role").String()
		if role != "" && role != "user" {
			return true
		}
		isPrompt := false
		hasFunctionResponse := false
		var text string
		content.Get("parts").ForEach(func(_, part gjson.Result) bool {
			if part.Get("functionResponse").Exists() {
				hasFunctionResponse = true
				return false
			}
			if t := part.Get("text"); t.Exists() {
				isPrompt = true
				if text == "" {
					text = t.String()
				}
			} else if part.Get("inlineData").Exists() || part.Get("fileData").Exists() {
				isPrompt = true
			}
			return true
		})
		if hasFunctionResponse || !isPrompt {
			return true
		}
		prompts++
		if !firstSeen {
			firstSeen = true
			if len(text) > 4096 {
				text = text[:4096]
			}
			b = append(b, text...)
		}
		return true
	})
	if prompts < 1 {
		prompts = 1
	}
	return string(b), prompts
}

// stableSessionUUID 把种子映射成格式合法的 UUIDv4（gemini-cli 的会话 ID 是 crypto.randomUUID）。
func stableSessionUUID(seed string) string {
	sum := sha256.Sum256([]byte("gemini-cli-session:v1:" + seed))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// WrapGenerateContentRequest 把 Gemini API 请求体（JSON 对象）包装成 Code Assist 请求体。
// identity 为零值时不写 user_prompt_id / session_id（客户端自带的 session_id 原样保留）。
func WrapGenerateContentRequest(model, project string, identity CodeAssistIdentity, inner []byte) ([]byte, error) {
	inner = bytes.TrimSpace(inner)
	parsed := gjson.ParseBytes(inner)
	if !parsed.IsObject() || !gjson.ValidBytes(inner) {
		return nil, errors.New("gemini request must be a JSON object")
	}

	type field struct{ key, raw string }
	known := make([]string, len(codeAssistRequestKeyOrder))
	var extra []field
	var clientSessionID string
	parsed.ForEach(func(k, v gjson.Result) bool {
		name := k.String()
		if name == codeAssistSessionIDKey {
			clientSessionID = v.Raw
			return true
		}
		for i, want := range codeAssistRequestKeyOrder {
			if name == want {
				known[i] = v.Raw
				return true
			}
		}
		extra = append(extra, field{key: k.Raw, raw: v.Raw})
		return true
	})

	out := make([]byte, 0, len(inner)+256)
	out = append(out, `{"model":`...)
	out = appendJSONString(out, model)
	out = append(out, `,"project":`...)
	out = appendJSONString(out, project)
	if identity.UserPromptID != "" {
		out = append(out, `,"user_prompt_id":`...)
		out = appendJSONString(out, identity.UserPromptID)
	}
	out = append(out, `,"request":{`...)
	first := true
	sep := func() {
		if !first {
			out = append(out, ',')
		}
		first = false
	}
	for i, raw := range known {
		if raw == "" {
			continue
		}
		sep()
		out = append(out, '"')
		out = append(out, codeAssistRequestKeyOrder[i]...)
		out = append(out, `":`...)
		out = append(out, raw...)
	}
	for _, f := range extra {
		sep()
		out = append(out, f.key...)
		out = append(out, ':')
		out = append(out, f.raw...)
	}
	switch {
	case identity.SessionID != "":
		sep()
		out = append(out, `"session_id":`...)
		out = appendJSONString(out, identity.SessionID)
	case clientSessionID != "":
		sep()
		out = append(out, `"session_id":`...)
		out = append(out, clientSessionID...)
	}
	out = append(out, "}}"...)
	return out, nil
}

// appendJSONString 追加与 JSON.stringify 一致的字符串（不做 HTML 转义）。
func appendJSONString(dst []byte, s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		// 字符串编码不会失败；保底输出空串而不是畸形 JSON。
		return append(dst, `""`...)
	}
	return append(dst, bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})...)
}
