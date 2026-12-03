//go:build unit

package geminicli

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

var uuidV4Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func topLevelKeys(t *testing.T, raw string) []string {
	t.Helper()
	var keys []string
	gjson.Parse(raw).ForEach(func(k, _ gjson.Result) bool {
		keys = append(keys, k.String())
		return true
	})
	return keys
}

func TestWrapGenerateContentRequestFollowsCapturedOrder(t *testing.T) {
	// 客户端字段顺序打乱、含官方没有的字段与客户端自带的 session_id。
	inner := `{"generationConfig":{"temperature":1,"topP":0.95},"session_id":"client-session","tools":[{"functionDeclarations":[{"name":"f","parametersJsonSchema":{"type":"object","properties":{"z":{"type":"number"},"a":{"type":"string"}}}}]}],"contents":[{"role":"user","parts":[{"text":"hi <b>&</b>"}]}],"systemInstruction":{"role":"user","parts":[{"text":"sys"}]},"x_extra":1.50,"safetySettings":[],"toolConfig":{"functionCallingConfig":{"mode":"AUTO"}}}`
	identity := CodeAssistIdentity{SessionID: "11111111-2222-4333-8444-555555555555", UserPromptID: "11111111-2222-4333-8444-555555555555########1"}

	out, err := WrapGenerateContentRequest("gemini-2.5-pro", "proj-1", identity, []byte(inner))
	require.NoError(t, err)
	require.True(t, json.Valid(out))

	require.Equal(t, []string{"model", "project", "user_prompt_id", "request"}, topLevelKeys(t, string(out)))
	request := gjson.GetBytes(out, "request").Raw
	require.Equal(t, []string{"contents", "systemInstruction", "tools", "toolConfig", "safetySettings", "generationConfig", "x_extra", "session_id"},
		topLevelKeys(t, request))

	// 值按原字节搬运：schema 属性顺序、数值字面量、HTML 字符都不变。
	require.Contains(t, request, `"properties":{"z":{"type":"number"},"a":{"type":"string"}}`)
	require.Contains(t, request, `"x_extra":1.50`)
	require.Contains(t, request, `"text":"hi <b>&</b>"`)
	require.Equal(t, identity.SessionID, gjson.Get(request, "session_id").String())
	require.Equal(t, identity.UserPromptID, gjson.GetBytes(out, "user_prompt_id").String())
}

func TestWrapGenerateContentRequestWithoutIdentityKeepsClientSession(t *testing.T) {
	out, err := WrapGenerateContentRequest("m", "p", CodeAssistIdentity{}, []byte(`{"session_id":"abc","contents":[]}`))
	require.NoError(t, err)
	require.Equal(t, `{"model":"m","project":"p","request":{"contents":[],"session_id":"abc"}}`, string(out))

	out, err = WrapGenerateContentRequest("m", "p", CodeAssistIdentity{}, []byte(` {} `))
	require.NoError(t, err)
	require.Equal(t, `{"model":"m","project":"p","request":{}}`, string(out))
}

func TestWrapGenerateContentRequestRejectsNonObjects(t *testing.T) {
	for _, bad := range []string{``, `[]`, `"x"`, `{"contents":`, `{"a":1}trailing`} {
		_, err := WrapGenerateContentRequest("m", "p", CodeAssistIdentity{}, []byte(bad))
		require.Error(t, err, bad)
	}
}

func TestBuildCodeAssistIdentity(t *testing.T) {
	turn1 := []byte(`{"systemInstruction":{"parts":[{"text":"sys"}]},"contents":[{"role":"user","parts":[{"text":"first question"}]}]}`)
	// 第二轮：模型调用工具 + 工具结果（不算用户输入）+ 新的用户输入。
	turn2 := []byte(`{"systemInstruction":{"parts":[{"text":"sys"}]},"contents":[
		{"role":"user","parts":[{"text":"first question"}]},
		{"role":"model","parts":[{"functionCall":{"name":"f","args":{}}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"f","response":{}}}]},
		{"role":"model","parts":[{"text":"answer"}]},
		{"role":"user","parts":[{"text":"follow up"}]}]}`)

	a := BuildCodeAssistIdentity("acct-1", turn1)
	b := BuildCodeAssistIdentity("acct-1", turn2)
	require.Regexp(t, uuidV4Pattern, a.SessionID)
	require.Equal(t, a.SessionID, b.SessionID, "same conversation keeps one session")
	require.Equal(t, a.SessionID+"########1", a.UserPromptID)
	require.Equal(t, b.SessionID+"########2", b.UserPromptID)

	require.NotEqual(t, a.SessionID, BuildCodeAssistIdentity("acct-2", turn1).SessionID, "accounts present distinct sessions")
	other := []byte(`{"contents":[{"role":"user","parts":[{"text":"another chat"}]}]}`)
	require.NotEqual(t, a.SessionID, BuildCodeAssistIdentity("acct-1", other).SessionID)

	empty := BuildCodeAssistIdentity("acct-1", []byte(`{}`))
	require.True(t, strings.HasSuffix(empty.UserPromptID, "########1"))
}
