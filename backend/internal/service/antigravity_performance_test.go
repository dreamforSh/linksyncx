//go:build unit

package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
)

func BenchmarkAntigravityPromptPreparation(b *testing.B) {
	body := []byte(`{"model":"gemini-4-neon","stream":true,"system":"Project instructions","messages":[{"role":"user","content":"start"}` +
		strings.Repeat(`,{"role":"assistant","content":"`+strings.Repeat("a", 2048)+`"},{"role":"user","content":"continue"}`, 64) + `]}`)
	var req antigravity.ClaudeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		b.Fatal(err)
	}
	s := &AntigravityGatewayService{}
	account := newAntigravityAccountWithObservedCatalog(0, antigravityGemini4TierCatalog)
	b.ReportAllocs()
	for b.Loop() {
		model := s.getMappedModelForThinkingLevel(account, req.Model, "high")
		if _, err := s.buildAntigravityCompatGeminiBodyForAccount(b.Context(), nil, account, body, &req, "test", model); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAntigravityFirstThinkingFrame(b *testing.B) {
	line := strings.SplitN(antigravityGemini4ThinkingToolStream(), "\n", 2)[0]
	b.ReportAllocs()
	for b.Loop() {
		processor := antigravity.NewStreamingProcessor("gemini-4-neon")
		if len(processor.ProcessLine(line)) == 0 {
			b.Fatal(processor.Err())
		}
	}
}
