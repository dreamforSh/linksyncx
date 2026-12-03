package service

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"sort"
	"sync"
)

// v1InternalRequestKeyOrder 是 request 内层字段的输出顺序：前六个与 2.37.0 Hub、agy 1.5.23 实抓一致，
// toolConfig / safetySettings 与 antigravity.GeminiRequest 结构体（Claude 转换路径）一致；
// 其余客户端字段按字母序排在后面（与原先整体 json.Marshal(map) 的顺序相同）。
var v1InternalRequestKeyOrder = [...]string{
	"contents", "systemInstruction", "tools", "labels", "generationConfig", "sessionId", "toolConfig", "safetySettings",
}

func isOrderedV1InternalRequestKey(key string) bool {
	for _, k := range v1InternalRequestKeyOrder {
		if k == key {
			return true
		}
	}
	return false
}

// v1MarshalOptions 让 v2 编码器产生与 encoding/json（v1）json.Marshal 完全相同的字节（HTML 转义、map 排序等）。
var v1MarshalOptions = jsonv1.DefaultOptionsV1()

// marshalWrappedV1InternalRequestMap 一次流式编码 v1internal 包装：外层 project, requestId, request, model,
// userAgent, requestType；request 内层按 v1InternalRequestKeyOrder 输出。
// 每个值仍按 v1 语义编码，字节与原先 json.Marshal 完全相同，只有 request 内层键顺序不同（差分测试保证）。
func marshalWrappedV1InternalRequestMap(projectID, requestID, model string, request map[string]any) ([]byte, error) {
	st, ok := v1InternalEncoderPool.Get().(*v1InternalEncoderState)
	if !ok {
		st = newV1InternalEncoderState()
	}
	defer st.release()
	enc := st.enc
	field := func(name string, value any) error {
		if err := enc.WriteToken(jsontext.String(name)); err != nil {
			return err
		}
		return jsonv2.MarshalEncode(enc, &value)
	}
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return nil, err
	}
	if err := field("project", projectID); err != nil {
		return nil, err
	}
	if err := field("requestId", requestID); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String("request")); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return nil, err
	}
	written := 0
	for _, key := range v1InternalRequestKeyOrder {
		if value, ok := request[key]; ok {
			if err := field(key, value); err != nil {
				return nil, err
			}
			written++
		}
	}
	if written < len(request) {
		rest := make([]string, 0, len(request)-written)
		for key := range request {
			if !isOrderedV1InternalRequestKey(key) {
				rest = append(rest, key)
			}
		}
		sort.Strings(rest)
		for _, key := range rest {
			if err := field(key, request[key]); err != nil {
				return nil, err
			}
		}
	}
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	if err := field("model", model); err != nil {
		return nil, err
	}
	// userAgent 固定为 antigravity、requestType 固定为 agent，与官方客户端一致。
	if err := field("userAgent", "antigravity"); err != nil {
		return nil, err
	}
	if err := field("requestType", "agent"); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	// Encoder 在顶层值之后追加换行，json.Marshal 不带；结果复制出池化缓冲。
	return bytes.Clone(bytes.TrimSuffix(st.buf.Bytes(), []byte{'\n'})), nil
}

// v1InternalEncoderState 复用编码器与缓冲（编码器内部的排序 / 转义缓冲也随之复用）。
type v1InternalEncoderState struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

// v1InternalEncoderPoolMaxBuffer 超过该容量的缓冲不放回池，避免偶发超大请求长期占用内存。
const v1InternalEncoderPoolMaxBuffer = 8 << 20

var v1InternalEncoderPool = sync.Pool{New: func() any { return newV1InternalEncoderState() }}

func newV1InternalEncoderState() *v1InternalEncoderState {
	st := &v1InternalEncoderState{}
	st.enc = jsontext.NewEncoder(&st.buf, v1MarshalOptions)
	return st
}

func (st *v1InternalEncoderState) release() {
	if st.buf.Cap() > v1InternalEncoderPoolMaxBuffer {
		return
	}
	st.buf.Reset()
	st.enc.Reset(&st.buf, v1MarshalOptions)
	v1InternalEncoderPool.Put(st)
}
