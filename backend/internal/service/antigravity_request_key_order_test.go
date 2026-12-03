//go:build unit

package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/tidwall/gjson"
)

// legacyWrappedV1Internal 是改动前的编码方式（整体 json.Marshal，request 内层键按字母序），作差分基准。
func legacyWrappedV1Internal(t *testing.T, projectID, requestID, model string, request map[string]any) []byte {
	t.Helper()
	out, err := json.Marshal(struct {
		Project     string `json:"project"`
		RequestID   string `json:"requestId"`
		Request     any    `json:"request"`
		Model       string `json:"model"`
		UserAgent   string `json:"userAgent"`
		RequestType string `json:"requestType"`
	}{projectID, requestID, request, model, "antigravity", "agent"})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func decodeRequestMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return m
}

func requestKeys(body []byte) []string {
	var keys []string
	gjson.GetBytes(body, "request").ForEach(func(k, _ gjson.Result) bool {
		keys = append(keys, k.String())
		return true
	})
	return keys
}

func TestMarshalWrappedV1InternalRequestKeyOrderMatchesCapture(t *testing.T) {
	antigravity.RecordModelEnums(&antigravity.FetchAvailableModelsResponse{Models: map[string]antigravity.ModelInfo{"gemini-3-flash": {Model: "MODEL_PLACEHOLDER_M18"}}})
	body := `{"zzExtra":1,"safetySettings":[{"category":"HARM_CATEGORY_HATE_SPEECH","threshold":"OFF"}],"toolConfig":{"functionCallingConfig":{"mode":"AUTO"}},` +
		`"sessionId":"-3841357894075526072","generationConfig":{"maxOutputTokens":65536,"thinkingConfig":{"includeThoughts":true,"thinkingBudget":8192}},` +
		`"tools":[{"functionDeclarations":[{"name":"read_file","description":"a <b> & c"}]}],"systemInstruction":{"role":"user","parts":[{"text":"sys   <tag>"}]},` +
		`"contents":[{"role":"user","parts":[{"text":"Say hi & <bye>"}]}],"cachedContent":"c1"}`
	for _, profile := range []string{antigravity.ClientProfileCLI, antigravity.ClientProfileApp} {
		req := decodeRequestMap(t, body)
		got, err := marshalWrappedV1InternalRequest("fake-project-123456", "gemini-3-flash", profile, req)
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid(got) {
			t.Fatalf("invalid JSON: %s", got)
		}
		want := []string{"contents", "systemInstruction", "tools", "labels", "generationConfig", "sessionId", "toolConfig", "safetySettings", "cachedContent", "zzExtra"}
		if keys := requestKeys(got); strings.Join(keys, ",") != strings.Join(want, ",") {
			t.Fatalf("%s request key order = %v, want %v", profile, keys, want)
		}
		var top []string
		gjson.ParseBytes(got).ForEach(func(k, _ gjson.Result) bool { top = append(top, k.String()); return true })
		if strings.Join(top, ",") != "project,requestId,request,model,userAgent,requestType" {
			t.Fatalf("top-level order = %v", top)
		}
		// 差分：每个值的字节与旧编码完全一致（转义规则不变），只有键顺序不同。
		legacy := legacyWrappedV1Internal(t, "fake-project-123456", gjson.GetBytes(got, "requestId").String(), "gemini-3-flash", req)
		for _, key := range want {
			if a, b := gjson.GetBytes(got, "request."+key).Raw, gjson.GetBytes(legacy, "request."+key).Raw; a != b {
				t.Fatalf("value of %s differs:\nnew %s\nold %s", key, a, b)
			}
		}
		for _, key := range []string{"project", "requestId", "model", "userAgent", "requestType"} {
			if a, b := gjson.GetBytes(got, key).Raw, gjson.GetBytes(legacy, key).Raw; a != b {
				t.Fatalf("top-level %s differs: %s vs %s", key, a, b)
			}
		}
		if len(got) != len(legacy) {
			t.Fatalf("length differs: new %d old %d", len(got), len(legacy))
		}
	}
}

func TestMarshalWrappedV1InternalRequestUnorderedKeysByteIdentical(t *testing.T) {
	// 没有已知字段时输出必须与旧编码逐字节一致。
	req := map[string]any{"b": []any{1.5, "x<y"}, "a": map[string]any{"z": nil, "c": true}, "cachedContent": "c"}
	got, err := marshalWrappedV1InternalRequestMap("p&q", "agent/x", "m<1>", req)
	if err != nil {
		t.Fatal(err)
	}
	if legacy := legacyWrappedV1Internal(t, "p&q", "agent/x", "m<1>", req); string(got) != string(legacy) {
		t.Fatalf("not byte identical:\nnew %s\nold %s", got, legacy)
	}
	empty, err := marshalWrappedV1InternalRequestMap("p", "r", "m", map[string]any{})
	if err != nil || string(empty) != `{"project":"p","requestId":"r","request":{},"model":"m","userAgent":"antigravity","requestType":"agent"}` {
		t.Fatalf("empty request: %s %v", empty, err)
	}
	// 嵌套对象里的同名键不受影响，只排 request 顶层。
	nested := map[string]any{
		"tools":      []any{map[string]any{"sessionId": "inner", "contents": 1}},
		"contents":   []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": `"request":{} "tools":[] \u2028 <x>`}}}},
		"toolConfig": nil,
	}
	gotNested, err := marshalWrappedV1InternalRequestMap("p", "r", "m", nested)
	if err != nil {
		t.Fatal(err)
	}
	legacyNested := legacyWrappedV1Internal(t, "p", "r", "m", nested)
	if keys := requestKeys(gotNested); strings.Join(keys, ",") != "contents,tools,toolConfig" || len(gotNested) != len(legacyNested) {
		t.Fatalf("nested order wrong: %s", gotNested)
	}
	for _, key := range []string{"contents", "tools", "toolConfig"} {
		if a, b := gjson.GetBytes(gotNested, "request."+key).Raw, gjson.GetBytes(legacyNested, "request."+key).Raw; a != b {
			t.Fatalf("nested value %s differs: %s vs %s", key, a, b)
		}
	}
}

// BenchmarkMarshalWrappedV1Internal 对比旧编码（整体 json.Marshal）与按序手写包装。
func BenchmarkMarshalWrappedV1Internal(b *testing.B) {
	for _, size := range []struct {
		name  string
		turns int
	}{{"small", 2}, {"256KB", 400}, {"2MB", 3200}} {
		var contents strings.Builder
		contents.WriteString(`[`)
		for i := 0; i < size.turns; i++ {
			if i > 0 {
				contents.WriteString(`,`)
			}
			role := "user"
			if i%2 == 1 {
				role = "model"
			}
			contents.WriteString(`{"role":"` + role + `","parts":[{"text":"` + strings.Repeat("lorem ipsum <dolor> & sit ", 25) + `"}]}`)
		}
		contents.WriteString(`]`)
		body := `{"contents":` + contents.String() + `,"systemInstruction":{"role":"user","parts":[{"text":"sys"}]},` +
			`"tools":[{"functionDeclarations":[{"name":"read_file","parameters":{"type":"object"}}]}],` +
			`"generationConfig":{"maxOutputTokens":65536},"sessionId":"-3841357894075526072"}`
		var req map[string]any
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			b.Fatal(err)
		}
		b.Run(size.name+"/legacy", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := json.Marshal(struct {
					Project     string `json:"project"`
					RequestID   string `json:"requestId"`
					Request     any    `json:"request"`
					Model       string `json:"model"`
					UserAgent   string `json:"userAgent"`
					RequestType string `json:"requestType"`
				}{"p", "agent/x", req, "gemini-3-flash", "antigravity", "agent"}); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(size.name+"/ordered", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := marshalWrappedV1InternalRequestMap("p", "agent/x", "gemini-3-flash", req); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
