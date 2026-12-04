package apicompat

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// This fixture exercises signed/initial thinking, redacted thinking, multiple
// text parts, escaped/unicode content, empty arguments, and an unclosed tool.
func anthropicResponsesAccumulationFixture(stopReason string) []AnthropicStreamEvent {
	return []AnthropicStreamEvent{
		{Type: "message_start", Message: &AnthropicResponse{ID: "msg_diff", Model: "claude-opus-5-5", Usage: AnthropicUsage{InputTokens: 10, CacheReadInputTokens: 5, CacheCreationInputTokens: 2}}},
		{Type: "ping"},
		{Type: "content_block_start"},
		{Type: "content_block_delta"},
		{Type: "content_block_start", ContentBlock: &AnthropicContentBlock{Type: "thinking", Thinking: "seed ", Signature: "sig-"}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "thinking_delta", Thinking: "考虑"}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "thinking_delta", Thinking: " <>&"}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "signature_delta", Signature: "one"}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "signature_delta", Signature: "-two"}},
		{Type: "content_block_stop"},
		{Type: "content_block_start", ContentBlock: &AnthropicContentBlock{Type: "text", Text: "ignored initial text"}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "text_delta", Text: "hello"}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "text_delta", Text: " 世界<>&"}},
		{Type: "content_block_stop"},
		{Type: "content_block_start", ContentBlock: &AnthropicContentBlock{Type: "text"}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "text_delta"}},
		{Type: "content_block_stop"},
		{Type: "content_block_start", ContentBlock: &AnthropicContentBlock{Type: "redacted_thinking", Data: "opaque"}},
		{Type: "content_block_stop"},
		{Type: "content_block_start", ContentBlock: &AnthropicContentBlock{Type: "tool_use", ID: "toolu_1", Name: "lookup", Input: json.RawMessage(`{"ignored":true}`)}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "input_json_delta", PartialJSON: `{"path":`}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "input_json_delta", PartialJSON: `"a<>&","n":`}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "input_json_delta", PartialJSON: `2}`}},
		{Type: "content_block_stop"},
		{Type: "content_block_start", ContentBlock: &AnthropicContentBlock{Type: "tool_use", ID: "toolu_2", Name: "empty"}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "input_json_delta"}},
		{Type: "content_block_stop"},
		{Type: "content_block_start", ContentBlock: &AnthropicContentBlock{Type: "tool_use", ID: "toolu_3", Name: "tail"}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "input_json_delta", PartialJSON: `{"tail":true}`}},
		{Type: "message_delta", Delta: &AnthropicDelta{StopReason: stopReason}, Usage: &AnthropicUsage{InputTokens: 13, CacheReadInputTokens: 11, CacheCreationInputTokens: 3, OutputTokens: 7}},
	}
}

func captureAnthropicResponsesFixture(t *testing.T, stopReason string, finalize bool) []string {
	t.Helper()
	state := NewAnthropicEventToResponsesState()
	state.Created = 123
	var events []ResponsesStreamEvent
	for _, event := range anthropicResponsesAccumulationFixture(stopReason) {
		events = append(events, AnthropicEventToResponsesEvents(&event, state)...)
	}
	if finalize {
		events = append(events, FinalizeAnthropicResponsesStream(state)...)
	} else {
		events = append(events, AnthropicEventToResponsesEvents(&AnthropicStreamEvent{Type: "message_stop"}, state)...)
	}
	if len(FinalizeAnthropicResponsesStream(state)) != 0 || len(AnthropicEventToResponsesEvents(&AnthropicStreamEvent{Type: "message_stop"}, state)) != 0 {
		t.Fatal("termination is not idempotent")
	}

	// Only random item IDs are normalized. Every other wire field, including
	// sequence/index numbers, explicit empty values, usage and opaque signatures,
	// is compared against output captured before the accumulation refactor.
	ids := make(map[string]string)
	var wire []string
	for _, event := range events {
		if event.Type == "response.output_item.added" {
			ids[event.Item.ID] = fmt.Sprintf("item_%d", len(ids))
		}
		data, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		line := string(data)
		for id, replacement := range ids {
			line = strings.ReplaceAll(line, id, replacement)
		}
		wire = append(wire, line)
	}
	return wire
}

func TestAnthropicResponsesAccumulationWireDiff(t *testing.T) {
	// Per-event SHA-256 snapshots of the original converter's JSON wire output.
	// Hashes keep the fixture compact without hiding any field from comparison;
	// failures print the complete changed event for diagnosis.
	want := []string{
		// Re-snapshotted 2026-12-03: thinking items now carry the
		// reasoning_summary_part.added/done lifecycle (events 2 and 6) and
		// reasoning_summary_text.done repeats the accumulated summary, matching the
		// Chat→Responses bridge; later sequence numbers shift by two. The redacted
		// thinking item has no summary text, so it gets no summary_part events.
		"c691dbf0a3772426414c38d55aebe9a4b98ad14cee7e198a5bc8b927c0ff3f36",
		"5c267648fb650f924badee9052180541af6d8419af21eebfdef094db13e54189",
		"6eee00ee7a26bafc888dee3bae8681394df13d22b9dcaa72c9d967dbc8cd8bbd",
		"56b5b9c342823ff1f2fd12ba1b1a200145ea7fd16259ae30e296a534e21e93f8",
		"cee8cfb4e9db274f5a5753ed7aae10908e180c3de3a5ec5740476c0df7a14962",
		"f9fb6b75b343479664691940cf0208ef8df997e337c3622bde08f14a930d2b54",
		"404b31368c5ca2f8c5207ce6a94f3f12c417805c3a7f3f35beec5b441915c27c",
		"e964ca9016f88525962f28f4737308ae10e042bbf56d73c9259ca7d72f57fe22",
		"3a88adc10efaf63bfdfb689e53ec04c1b34ebab801d34dfcb48c507adebe8eaf",
		"2199e419a54e51c251bf5d9997c8e72f771b78975023a29f1d72debca5d49b0d",
		"f06cebc8f2562399f107306a85e2fec9216a93878fb597aa7ff60ecba625c9f7",
		"67c2bf20e9bb4bebb8bbf51a66fbd2d031bb474878edb8e95d7503a0ec6c7923",
		"696ccf0b663be441408e0c1e4dbdb903f81dad3f6d1bad641383f2ba1c7060a3",
		"81eca330324bc07dbfcdfefd48bc057d9a2c8ed2eafda3c18b2232dbc6af242a",
		"99db5e51c23009028ec987dc474ec799446ed7ad916037dea557ba0f4f01f5df",
		"77bbefb97fea18d343aeecbb449c85f5ba0e4358c821d163cbcf793f2a187501",
		"20af8f73a3b0b34ceba90e5ecd3376d56e3675f2e9d676cc07cfa660fccb955e",
		"02632f35a90b2f0a26f4e2e0ab8bbaad610cf2e66e8f35ebb21ea75f390dca0c",
		"843fb9814000b3aebeb8e8be4f3b074ce590ea07aa148a7f70a45d106d3c9c5e",
		"8acd073631affe66ee9df84c1c9ff124016a8cfe3fee683a4f8a62d682e8193f",
		"2eb812c9ee2b77d1eddf2191f3ae0bfdf95d58abf67c777bd5240e208cdbf541",
		"b3cfa307b83f6d1720f2465a28a3c6cadbbf71e78c479a036e552a9659818f6a",
		"5d1ac4ce0423291745dbf75c29a53f45df12c25fa9dba16d0ee70eb8b5128930",
		"47fefe7bb969ce38e8ff55397bc34bb068861f359c18d9b1b2245fb85af825e8",
		"22840fa4d30ceb90973d4a645b88285b8a66d0d24e332298126e5070586540fc",
		"ee9cc60ed8618c2c52cece050fcb767da5448c7fcbefb2014694f27be5271633",
		"6fa70a1da3659a38270a096972a6d17bf8262f8ca8c5c4de95f4f91631a2d5aa",
		"855eeadaadcdae92204219192cac4255773418477b98d07d3b5b9b1066673023",
		"b4655c1a2fda37025fdc19a42dc8b11ffe801af15da47e04f203c5b929c9112b",
		"efdc005deac654076b6c5d6a47656058e828a0cb508f0caf71aad21c1183c3ef",
		"dfabd3246be9c6c11b7658f0147f21581195b3a308bd28b07f9a53742c51deaf",
		"764135680c462a50dbfbabc069088eeb9af507f5a0ad34f7823df162445b58d3",
		"137bc5483c9a3d0aa519477169b9fb2ba94886d36eb05371b20ee57447fe01ca",
		"7fdb25b7fef24615d2edf26c2009af45e0b337d112ddb3966697ae82091b4c25",
	}
	for _, finalize := range []bool{false, true} {
		t.Run(fmt.Sprintf("finalize=%t", finalize), func(t *testing.T) {
			got := captureAnthropicResponsesFixture(t, "end_turn", finalize)
			if len(got) != len(want) {
				t.Fatalf("event count = %d, want %d; events:\n%s", len(got), len(want), strings.Join(got, "\n"))
			}
			for i := range want {
				if hash := fmt.Sprintf("%x", sha256.Sum256([]byte(got[i]))); hash != want[i] {
					t.Errorf("event %d changed: SHA-256 = %s, want %s; event:\n%s", i, hash, want[i], got[i])
				}
			}
		})
	}
}

func TestAnthropicResponsesDeltaOnlyChatEventDiff(t *testing.T) {
	for _, stopReason := range []string{"end_turn", "max_tokens"} {
		for _, finalize := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/finalize=%t", stopReason, finalize), func(t *testing.T) {
				full := NewAnthropicEventToResponsesState()
				delta := NewAnthropicEventToResponsesState()
				delta.DeltaOnly = true
				fullChat := NewResponsesEventToChatState()
				deltaChat := NewResponsesEventToChatState()
				fullChat.Created, deltaChat.Created = 123, 123
				fullChat.IncludeUsage, deltaChat.IncludeUsage = true, true
				toChatWire := func(events []ResponsesStreamEvent, state *ResponsesEventToChatState) []string {
					var wire []string
					for _, event := range events {
						for _, chunk := range ResponsesEventToChatChunks(&event, state) {
							data, err := ChatChunkToSSE(chunk)
							if err != nil {
								t.Fatal(err)
							}
							wire = append(wire, data)
						}
					}
					return wire
				}
				compare := func(label string, fullEvents, deltaEvents []ResponsesStreamEvent) {
					t.Helper()
					want := toChatWire(fullEvents, fullChat)
					got := toChatWire(deltaEvents, deltaChat)
					if !slices.Equal(got, want) {
						t.Errorf("%s Chat event diff:\n got %v\nwant %v", label, got, want)
					}
					if len(fullEvents) != len(deltaEvents) {
						t.Fatalf("%s Responses event count = %d, want %d", label, len(deltaEvents), len(fullEvents))
					}
					for i := range fullEvents {
						if deltaEvents[i].Type != fullEvents[i].Type || deltaEvents[i].SequenceNumber != fullEvents[i].SequenceNumber {
							t.Errorf("%s event %d lifecycle changed: got %s/%d, want %s/%d", label, i, deltaEvents[i].Type, deltaEvents[i].SequenceNumber, fullEvents[i].Type, fullEvents[i].SequenceNumber)
						}
					}
				}
				for i, event := range anthropicResponsesAccumulationFixture(stopReason) {
					compare(fmt.Sprintf("input event %d (%s)", i, event.Type), AnthropicEventToResponsesEvents(&event, full), AnthropicEventToResponsesEvents(&event, delta))
				}
				if finalize {
					compare("finalize", FinalizeAnthropicResponsesStream(full), FinalizeAnthropicResponsesStream(delta))
				} else {
					event := AnthropicStreamEvent{Type: "message_stop"}
					compare("message_stop", AnthropicEventToResponsesEvents(&event, full), AnthropicEventToResponsesEvents(&event, delta))
				}
				if !slices.Equal(toChatWire(FinalizeAnthropicResponsesStream(full), fullChat), toChatWire(FinalizeAnthropicResponsesStream(delta), deltaChat)) {
					t.Error("repeated finalization differs")
				}
			})
		}
	}
}

func TestAnthropicResponsesDeltaOnlyDoesNotRetainText(t *testing.T) {
	state := NewAnthropicEventToResponsesState()
	state.DeltaOnly = true
	for i, event := range anthropicResponsesAccumulationFixture("end_turn") {
		AnthropicEventToResponsesEvents(&event, state)
		if state.TextAccum != "" || state.CurrentSummary != "" || state.CurrentThinking.Type != "" || state.CurrentThinking.Thinking != "" || state.CurrentThinking.Signature != "" || state.CurrentThinking.Data != "" {
			t.Fatalf("event %d retains text/thinking: text=%q summary=%q thinking=%+v", i, state.TextAccum, state.CurrentSummary, state.CurrentThinking)
		}
		if (state.textAccumBuffer != nil && state.textAccumBuffer.Len() != 0) || (state.currentSummaryBuffer != nil && state.currentSummaryBuffer.Len() != 0) || (state.currentSignatureBuffer != nil && state.currentSignatureBuffer.Len() != 0) || len(state.CurrentContent) != 0 || len(state.Outputs) != 0 {
			t.Fatalf("event %d retains text/thinking buffers or completed outputs", i)
		}
	}
	terminal := FinalizeAnthropicResponsesStream(state)
	if len(terminal) == 0 || terminal[len(terminal)-1].Response == nil || len(terminal[len(terminal)-1].Response.Output) != 0 {
		t.Fatalf("DeltaOnly terminal response must have empty output: %+v", terminal)
	}
}

func TestAnthropicResponsesDeltaOnlyArgumentsDoneRecovery(t *testing.T) {
	state := NewAnthropicEventToResponsesState()
	state.DeltaOnly = true
	chat := NewResponsesEventToChatState()
	var arguments strings.Builder
	for _, event := range []AnthropicStreamEvent{
		{Type: "message_start", Message: &AnthropicResponse{ID: "msg_recovery"}},
		{Type: "content_block_start", ContentBlock: &AnthropicContentBlock{Type: "tool_use", ID: "toolu_recovery", Name: "lookup"}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "input_json_delta", PartialJSON: `{"a":`}},
		{Type: "content_block_delta", Delta: &AnthropicDelta{Type: "input_json_delta", PartialJSON: `1}`}},
		{Type: "content_block_stop"},
		{Type: "message_stop"},
	} {
		for _, response := range AnthropicEventToResponsesEvents(&event, state) {
			// Simulate a downstream consumer missing the last argument delta. The
			// full done payload must remain available to repair that missing tail.
			if response.Type == "response.function_call_arguments.delta" && response.Delta == `1}` {
				continue
			}
			for _, chunk := range ResponsesEventToChatChunks(&response, chat) {
				for _, choice := range chunk.Choices {
					for _, call := range choice.Delta.ToolCalls {
						_, _ = arguments.WriteString(call.Function.Arguments)
					}
				}
			}
		}
	}
	if got := arguments.String(); got != `{"a":1}` {
		t.Errorf("recovered tool arguments = %q, want %q", got, `{"a":1}`)
	}
}

func TestAnthropicResponsesAccumulationPublicSnapshots(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delta AnthropicDelta
		field func(*AnthropicEventToResponsesState) *string
	}{
		{"text", AnthropicDelta{Type: "text_delta", Text: "-delta"}, func(s *AnthropicEventToResponsesState) *string { return &s.TextAccum }},
		{"thinking", AnthropicDelta{Type: "thinking_delta", Thinking: "-delta"}, func(s *AnthropicEventToResponsesState) *string { return &s.CurrentSummary }},
		{"arguments", AnthropicDelta{Type: "input_json_delta", PartialJSON: "-delta"}, func(s *AnthropicEventToResponsesState) *string { return &s.CurrentArgs }},
		{"signature", AnthropicDelta{Type: "signature_delta", Signature: "-delta"}, func(s *AnthropicEventToResponsesState) *string { return &s.CurrentThinking.Signature }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := NewAnthropicEventToResponsesState()
			state.PreserveThinkingSignatures = true
			field := tc.field(state)
			*field = "seed"
			event := AnthropicStreamEvent{Type: "content_block_delta", Delta: &tc.delta}
			AnthropicEventToResponsesEvents(&event, state)
			if *field != "seed-delta" {
				t.Fatalf("public snapshot = %q, want seed-delta", *field)
			}
			snapshot := *field
			for range 1024 {
				AnthropicEventToResponsesEvents(&event, state)
			}
			if want := "seed" + strings.Repeat("-delta", 1025); *field != want {
				t.Fatalf("public snapshot length = %d, want %d", len(*field), len(want))
			}
			if snapshot != "seed-delta" {
				t.Errorf("previous snapshot mutated: %q", snapshot)
			}
			// Public fields remain writable, including replacements with the same
			// length as the current builder view.
			*field = strings.Repeat("r", len(*field))
			want := *field + "-delta"
			AnthropicEventToResponsesEvents(&event, state)
			if *field != want {
				t.Error("replacement of public snapshot was ignored")
			}
			*field = ""
			AnthropicEventToResponsesEvents(&event, state)
			if *field != "-delta" {
				t.Errorf("reset public snapshot = %q, want -delta", *field)
			}
		})
	}
}
