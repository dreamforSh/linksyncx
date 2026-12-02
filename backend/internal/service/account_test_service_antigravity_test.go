//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAntigravityConnectionTestModel(t *testing.T) {
	t.Parallel()

	require.Equal(t, "claude-sonnet-4-6", antigravityConnectionTestModel(""))
	require.Equal(t, "gemini-3.1-pro-preview", antigravityConnectionTestModel("gemini-3.1-pro-preview"))
}

func TestBuildGeminiTestRequest_TextModelUsesPromptAndSufficientTokens(t *testing.T) {
	t.Parallel()

	svc := &AntigravityGatewayService{}
	body, err := svc.buildGeminiTestRequestWithThinking("proj-1", "gemini-3.1-pro", "gemini-3.1-pro", "hi there", "")
	require.NoError(t, err)

	var wrapped map[string]any
	require.NoError(t, json.Unmarshal(body, &wrapped))
	require.Equal(t, "gemini-3.1-pro", wrapped["model"])

	req := wrapped["request"].(map[string]any)
	contents := req["contents"].([]any)
	parts := contents[0].(map[string]any)["parts"].([]any)
	require.Equal(t, "hi there", parts[0].(map[string]any)["text"])

	genConfig := req["generationConfig"].(map[string]any)
	require.Equal(t, float64(antigravityTestMaxOutputTokens), genConfig["maxOutputTokens"],
		"thinking 模型需要足够的输出额度才能给出可见回复")

	sys := req["systemInstruction"].(map[string]any)
	sysParts := sys["parts"].([]any)
	require.Contains(t, sysParts[0].(map[string]any)["text"], "You are Antigravity")
}

func TestBuildGeminiTestRequest_DefaultPromptWhenEmpty(t *testing.T) {
	t.Parallel()

	svc := &AntigravityGatewayService{}
	body, err := svc.buildGeminiTestRequestWithThinking("proj-1", "gemini-3.1-pro", "gemini-3.1-pro", "  ", "")
	require.NoError(t, err)
	require.Contains(t, string(body), defaultGeminiTextTestPrompt)
}

func TestBuildGeminiTestRequest_ImageModel(t *testing.T) {
	t.Parallel()

	svc := &AntigravityGatewayService{}
	body, err := svc.buildGeminiTestRequestWithThinking("proj-1", "gemini-3.1-flash-image", "gemini-3.1-flash-image", "draw a cat", "")
	require.NoError(t, err)

	var wrapped map[string]any
	require.NoError(t, json.Unmarshal(body, &wrapped))

	req := wrapped["request"].(map[string]any)
	genConfig := req["generationConfig"].(map[string]any)
	require.Equal(t, []any{"TEXT", "IMAGE"}, genConfig["responseModalities"])
	_, hasCap := genConfig["maxOutputTokens"]
	require.False(t, hasCap, "图像模型不应限制 maxOutputTokens")

	contents := req["contents"].([]any)
	parts := contents[0].(map[string]any)["parts"].([]any)
	require.Equal(t, "draw a cat", parts[0].(map[string]any)["text"])
}

func TestBuildClaudeTestRequest_UsesPromptAndSufficientTokens(t *testing.T) {
	t.Parallel()

	svc := &AntigravityGatewayService{}
	body, err := svc.buildClaudeTestRequest("proj-1", "claude-sonnet-4-6", "hello")
	require.NoError(t, err)

	var wrapped map[string]any
	require.NoError(t, json.Unmarshal(body, &wrapped))
	req := wrapped["request"].(map[string]any)
	genConfig := req["generationConfig"].(map[string]any)
	require.Equal(t, float64(antigravityTestMaxOutputTokens), genConfig["maxOutputTokens"])
	require.Contains(t, string(body), "hello")
}

func TestExtractTestPartsFromSSEResponse_SplitsThoughtAndAnswer(t *testing.T) {
	t.Parallel()

	sse := "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"thinking...\",\"thought\":true}]}}]}}\n" +
		"data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Hello!\"}]}}]}}\n\n"
	text, thinking, images := extractTestPartsFromSSEResponse([]byte(sse))
	require.Equal(t, "Hello!", text)
	require.Equal(t, "thinking...", thinking)
	require.Empty(t, images)
}

func TestExtractTestPartsFromSSEResponse_ThoughtOnlyPreserved(t *testing.T) {
	t.Parallel()

	sse := "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"ponder\",\"thought\":true}]}}]}}\n\n"
	text, thinking, _ := extractTestPartsFromSSEResponse([]byte(sse))
	require.Empty(t, text)
	require.Equal(t, "ponder", thinking)
}

func TestExtractTestPartsFromSSEResponse_Image(t *testing.T) {
	t.Parallel()

	sse := "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"inlineData\":{\"mimeType\":\"image/png\",\"data\":\"QUJD\"}}]}}]}}\n\n"
	text, thinking, images := extractTestPartsFromSSEResponse([]byte(sse))
	require.Empty(t, text)
	require.Empty(t, thinking)
	require.Len(t, images, 1)
	require.Equal(t, "data:image/png;base64,QUJD", images[0].URL)
	require.Equal(t, "image/png", images[0].MimeType)
}

func TestAntigravityBuildGeminiTestRequest_IncludesValidatedToolConfig(t *testing.T) {
	t.Parallel()

	svc := &AntigravityGatewayService{}
	raw, err := svc.buildGeminiTestRequestWithThinking("proj-123", "gemini-3.8-flash-high", "gemini-3.8-flash-high", "", "")
	require.NoError(t, err)

	var v1Req map[string]any
	require.NoError(t, json.Unmarshal(raw, &v1Req))
	require.Equal(t, "proj-123", v1Req["project"])
	require.Equal(t, "gemini-3.8-flash-high", v1Req["model"])

	inner, ok := v1Req["request"].(map[string]any)
	require.True(t, ok)
	toolCfg, ok := inner["toolConfig"].(map[string]any)
	require.True(t, ok, "expected toolConfig to be present in Gemini test request")
	fcCfg, ok := toolCfg["functionCallingConfig"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "VALIDATED", fcCfg["mode"])
}

func TestExtractTestPartsFromSSEResponse_ExtractsTextAndInlineImages(t *testing.T) {
	t.Parallel()

	sse := "data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Here is your image\"},{\"inlineData\":{\"mimeType\":\"image/png\",\"data\":\"iVBORw0KGgo=\"}}]}}]}}\n\n"
	text, thinking, images := extractTestPartsFromSSEResponse([]byte(sse))
	require.Equal(t, "Here is your image", text)
	require.Empty(t, thinking)
	require.Len(t, images, 1)
	require.Equal(t, "image/png", images[0].MimeType)
	require.Equal(t, "data:image/png;base64,iVBORw0KGgo=", images[0].URL)
}

func TestAntigravityShouldUseGeminiTestBuilder_UsesMappedModel(t *testing.T) {
	t.Parallel()

	require.True(t, shouldUseAntigravityGeminiTestRequest("custom-alias", "gemini-2.5-flash"))
	require.True(t, shouldUseAntigravityGeminiTestRequest("gemini-3.1-pro", "gemini-pro-agent"))
	require.False(t, shouldUseAntigravityGeminiTestRequest("gemini-alias", "claude-sonnet-4-6"))
	require.False(t, shouldUseAntigravityGeminiTestRequest("claude-sonnet-4-6", "claude-sonnet-4-6"))
}

// 与其他平台一致：连接测试发送管理员的提示词（默认 "hi"），并给思考模型留出回答空间。
// Gemini 4 / 思考变体使用更高的 antigravityThinkingTestMaxOutputTokens。
func TestAntigravityBuildGeminiTestRequest_UsesPromptAndRoomToAnswer(t *testing.T) {
	t.Parallel()

	svc := &AntigravityGatewayService{}
	for _, tc := range []struct{ prompt, want string }{{"hello there", "hello there"}, {"", "hi"}, {"   ", "hi"}} {
		raw, err := svc.buildGeminiTestRequestWithThinking("proj-123", "gemini-4-argon-high", "gemini-4-argon-high", tc.prompt, "")
		require.NoError(t, err)
		var v1Req map[string]any
		require.NoError(t, json.Unmarshal(raw, &v1Req))
		inner := v1Req["request"].(map[string]any)
		parts := inner["contents"].([]any)[0].(map[string]any)["parts"].([]any)
		require.Equal(t, tc.want, parts[0].(map[string]any)["text"], "prompt %q", tc.prompt)
		genCfg := inner["generationConfig"].(map[string]any)
		require.EqualValues(t, antigravityThinkingTestMaxOutputTokens, genCfg["maxOutputTokens"])
		require.GreaterOrEqual(t, antigravityTestMaxOutputTokens, 128, "a thinking model needs room to answer")
	}
}

func TestAntigravityBuildClaudeTestRequest_UsesPromptAndRoomToAnswer(t *testing.T) {
	t.Parallel()

	svc := &AntigravityGatewayService{}
	raw, err := svc.buildClaudeTestRequest("proj-123", "claude-sonnet-4-6", "hello there")
	require.NoError(t, err)
	require.Contains(t, string(raw), "hello there")
	require.NotContains(t, string(raw), `"text":"."`)

	raw, err = svc.buildClaudeTestRequest("proj-123", "claude-sonnet-4-6", "")
	require.NoError(t, err)
	require.Contains(t, string(raw), `"hi"`)
}
