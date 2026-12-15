//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAntigravityPromptSessionAffinity(t *testing.T) {
	s := &GatewayService{}
	hash := func(protocol, body, platform string, keyID int64, session string) string {
		parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(body)), protocol)
		require.NoError(t, err)
		parsed.SessionContext = &SessionContext{APIKeyID: keyID, ClientSessionID: session}
		return s.GenerateSessionHashForPlatform(parsed, platform)
	}
	const initial = `{"messages":[{"role":"user","content":[{"type":"text","text":"start here","cache_control":{"type":"ephemeral"}}]}]}`
	const continued = `{"messages":[{"role":"user","content":"start here"},{"role":"assistant","content":"answer"},{"role":"user","content":[{"type":"text","text":"continue","cache_control":{"type":"ephemeral"}}]}]}`
	const other = `{"messages":[{"role":"user","content":"unrelated"}]}`
	const input = `{"input":[{"role":"user","content":[{"type":"input_text","text":"start here"}]},{"role":"assistant","content":"first answer"}]}`
	const cached = `{"prompt_cache_key":"my-key","input":"new input"}`
	const chatCached = `{"prompt_cache_key":"my-key","messages":[{"role":"user","content":"different"}]}`
	a := hash("anthropic", initial, PlatformAntigravity, 1, "")
	require.NotEmpty(t, a)
	require.Equal(t, a, hash("anthropic", continued, PlatformAntigravity, 1, ""))
	require.Equal(t, a, hash("responses", input, PlatformAntigravity, 1, ""))
	require.NotEqual(t, a, hash("anthropic", initial, PlatformAntigravity, 2, ""))
	require.NotEqual(t, a, hash("anthropic", other, PlatformAntigravity, 1, ""))
	require.NotEqual(t, hash("anthropic", initial, PlatformAnthropic, 1, ""), hash("anthropic", continued, PlatformAnthropic, 1, ""))
	b := hash("responses", cached, PlatformAntigravity, 1, "")
	require.NotEmpty(t, b)
	require.Equal(t, b, hash("chat_completions", chatCached, PlatformAntigravity, 1, ""))
	require.NotEqual(t, b, hash("responses", cached, PlatformAntigravity, 2, ""))
	require.NotEqual(t, b, hash("responses", cached, PlatformAntigravity, 1, "explicit"))
	require.Equal(t, hash("responses", cached, PlatformAntigravity, 1, "explicit"), hash("anthropic", other, PlatformAntigravity, 1, "explicit"))
}
