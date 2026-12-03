//go:build unit

package antigravity

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
)

// legacyStreamEventFrame 是 formatEvents 快路径之前的逐事件序列化（原样保留的 map 版本），用作差分基准。
func legacyStreamEventFrame(t *testing.T, event apicompat.AnthropicStreamEvent) []byte {
	t.Helper()
	data := map[string]any{"type": event.Type}
	if event.Index != nil {
		data["index"] = *event.Index
	}
	switch event.Type {
	case "content_block_start":
		block := event.ContentBlock
		content := map[string]any{"type": block.Type}
		switch block.Type {
		case "text":
			content["text"] = block.Text
		case "thinking":
			content["thinking"] = block.Thinking
			content["signature"] = block.Signature
		}
		data["content_block"] = content
	case "content_block_delta":
		delta := event.Delta
		content := map[string]any{"type": delta.Type}
		switch delta.Type {
		case "text_delta":
			content["text"] = delta.Text
		case "thinking_delta":
			content["thinking"] = delta.Thinking
		case "signature_delta":
			content["signature"] = delta.Signature
		case "input_json_delta":
			content["partial_json"] = delta.PartialJSON
		}
		data["delta"] = content
	}
	jsonData, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	b.WriteString("event: ")
	b.WriteString(event.Type)
	b.WriteString("\ndata: ")
	b.Write(jsonData)
	b.WriteString("\n\n")
	return b.Bytes()
}

var fastEventAlphabet = []string{"a", "Z", " ", "<", ">", "&", "\"", "\\", "\n", "\t", "\x00", "\x1f", " ", " ", "é", "中", "😀", "\xff", "\xc3", "/", "\u007f", "�"}

func randomFastEventString(r *rand.Rand) string {
	n := r.Intn(24)
	var b bytes.Buffer
	for i := 0; i < n; i++ {
		b.WriteString(fastEventAlphabet[r.Intn(len(fastEventAlphabet))])
	}
	return b.String()
}

func TestFastStreamEventMatchesLegacyMapSerialization(t *testing.T) {
	r := rand.New(rand.NewSource(20261203))
	for i := 0; i < 5000; i++ {
		idx := r.Intn(1000)
		s1, s2 := randomFastEventString(r), randomFastEventString(r)
		events := []apicompat.AnthropicStreamEvent{
			{Type: "content_block_delta", Index: &idx, Delta: &apicompat.AnthropicDelta{Type: "text_delta", Text: s1}},
			{Type: "content_block_delta", Index: &idx, Delta: &apicompat.AnthropicDelta{Type: "thinking_delta", Thinking: s1}},
			{Type: "content_block_delta", Index: &idx, Delta: &apicompat.AnthropicDelta{Type: "signature_delta", Signature: s2}},
			{Type: "content_block_delta", Index: &idx, Delta: &apicompat.AnthropicDelta{Type: "input_json_delta", PartialJSON: s1}},
			{Type: "content_block_stop", Index: &idx},
			{Type: "content_block_start", Index: &idx, ContentBlock: &apicompat.AnthropicContentBlock{Type: "text", Text: s1}},
			{Type: "content_block_start", Index: &idx, ContentBlock: &apicompat.AnthropicContentBlock{Type: "thinking", Thinking: s1, Signature: s2}},
		}
		for _, event := range events {
			var fast bytes.Buffer
			if !appendFastStreamEvent(&fast, &event) {
				t.Fatalf("event %+v should take the fast path", event)
			}
			if want := legacyStreamEventFrame(t, event); !bytes.Equal(fast.Bytes(), want) {
				t.Fatalf("fast frame differs for %q\nfast: %q\nwant: %q", s1, fast.Bytes(), want)
			}
		}
	}
}

func TestFastStreamEventLeavesOtherEventsToMapPath(t *testing.T) {
	idx := 0
	for _, event := range []apicompat.AnthropicStreamEvent{
		{Type: "message_start"},
		{Type: "message_delta", Delta: &apicompat.AnthropicDelta{}},
		{Type: "content_block_start", Index: &idx, ContentBlock: &apicompat.AnthropicContentBlock{Type: "tool_use"}},
		{Type: "content_block_delta", Index: &idx, Delta: &apicompat.AnthropicDelta{Type: "unknown_delta"}},
		{Type: "content_block_delta", Delta: &apicompat.AnthropicDelta{Type: "text_delta"}},
	} {
		var buf bytes.Buffer
		if appendFastStreamEvent(&buf, &event) || buf.Len() != 0 {
			t.Fatalf("event %+v must stay on the map path", event)
		}
	}
}
