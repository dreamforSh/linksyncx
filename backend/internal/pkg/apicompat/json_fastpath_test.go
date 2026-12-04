package apicompat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var jsonFastpathSamples = []string{
	``, ` `, "\t\n\r ", `"a"`, ` "a" `, `"é\n"`, `""`, `null`, ` null `, `nul`, `nulls`,
	`[]`, ` [1,2] `, `[{"type":"text","text":"x"}]`, `{}`, `{"a":1}`, `1`, `-1`, `true`, `false`,
	`"unterminated`, `["unterminated`, `x`, " \"a\"", "\"a\" ", `"a" "b"`, `"a",`,
	"\ufeff\"a\"", `"bad \x"`, `"\ud800"`, "\"\xff\"",
}

// unmarshalJSONString must agree with json.Unmarshal into a string on both
// the written value and whether the error is nil.
func TestUnmarshalJSONStringMatchesEncodingJSON(t *testing.T) {
	for _, sample := range jsonFastpathSamples {
		var want, got string
		wantErr := json.Unmarshal([]byte(sample), &want)
		gotErr := unmarshalJSONString([]byte(sample), &got)
		require.Equal(t, wantErr == nil, gotErr == nil, "error mismatch for %q (%v / %v)", sample, wantErr, gotErr)
		require.Equal(t, want, got, "value mismatch for %q", sample)
	}
	var nilRaw json.RawMessage
	var want, got string
	require.Equal(t, json.Unmarshal(nilRaw, &want) == nil, unmarshalJSONString(nilRaw, &got) == nil)
}

func TestBytesTrimSpaceMatchesStringsTrimSpace(t *testing.T) {
	for _, sample := range append(jsonFastpathSamples, "  x  ", " \u0085x\u0085 ", "\v\fx\v\f") {
		want := json.RawMessage(strings.TrimSpace(sample))
		got := bytesTrimSpace(json.RawMessage(sample))
		require.Equal(t, string(want), string(got), "sample %q", sample)
		require.NotNil(t, got, "sample %q", sample)
	}
	require.NotNil(t, bytesTrimSpace(nil))
}

// The trimmed slice aliases its input; appending to it must not write into
// the bytes that follow it.
func TestBytesTrimSpaceAppendDoesNotClobberInput(t *testing.T) {
	raw := json.RawMessage(`  "a"  , "rest"`)
	original := string(raw)
	trimmed := bytesTrimSpace(raw[:7])
	require.Equal(t, `"a"`, string(trimmed))
	_ = append(trimmed, 'X', 'Y', 'Z')
	require.Equal(t, original, string(raw))
}

// Without a tool_search declaration EffectiveResponsesTools skips the history
// decode; the result must stay what it was, additional_tools included.
func TestEffectiveResponsesToolsWithoutToolSearchKeepsTools(t *testing.T) {
	req := &ResponsesRequest{
		Tools: []ResponsesTool{{Type: "function", Name: "read"}},
		Input: json.RawMessage(`[
			{"type":"message","role":"user","content":"hi"},
			{"type":"additional_tools","tools":[{"type":"function","name":"write"}]},
			{"type":"tool_search_output","status":"completed","tools":[{"type":"function","name":"hidden"}]}
		]`),
	}
	tools, err := EffectiveResponsesTools(req)
	require.NoError(t, err)
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	require.Equal(t, []string{"read", "write"}, names)
}
