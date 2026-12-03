//go:build unit

package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
)

// legacyExtractImageInputSize 是最小结构预解码之前的原实现，用作差分基准。
func legacyExtractImageInputSize(body []byte) string {
	var req antigravity.GeminiRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return ""
	}
	if req.GenerationConfig != nil && req.GenerationConfig.ImageConfig != nil {
		return strings.TrimSpace(req.GenerationConfig.ImageConfig.ImageSize)
	}
	return ""
}

func TestExtractImageInputSizeMatchesLegacy(t *testing.T) {
	svc := &AntigravityGatewayService{}
	cases := []string{
		`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"imageConfig":{"imageSize":"2K"}}}`,
		`{"generationConfig":{"imageConfig":{"imageSize":"  4K "}}}`,
		`{"generationConfig":{"imageConfig":{"imageSize":"   "}}}`,
		`{"generationConfig":{"imageConfig":{}}}`,
		`{"generationConfig":{"IMAGECONFIG":{"ImageSize":"1K"}}}`,
		`{"GenerationConfig":{"imageConfig":{"imagesize":"1K"}}}`,
		`{"generationConfig":{"imageConfig":{"imageSize":"2K","aspectRatio":12}}}`,
		`{"contents":"not-an-array","generationConfig":{"imageConfig":{"imageSize":"2K"}}}`,
		`{"generationConfig":{"temperature":"hot","imageConfig":{"imageSize":"2K"}}}`,
		`{"generationConfig":{"imageConfig":{"imageSize":2}}}`,
		`{"generationConfig":"x"}`,
		`{"generationConfig":null}`,
		`{"generationConfig":{"imageConfig":{"imageSize":"1K"}},"generationConfig":{"imageConfig":{"imageSize":"4K"}}}`,
		`{"generationConfig":{"imageConfig":{"imageSize":"1K"}},"generationConfig":{"maxOutputTokens":5}}`,
		`{"generationConfig":{"imageConfig":{"imageSize":"2K"}}`,
		`not json`,
		``,
		`{"generationConfig":{"imageConfig":{"imageSize":"2K"}}}`,
		`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"AAAA"}}]}],"generationConfig":{"imageConfig":{"imageSize":"1K"},"responseModalities":["IMAGE"]}}`,
		`{"contents":[{"role":"user","parts":[{"text":5}]}],"generationConfig":{"imageConfig":{"imageSize":"1K"}}}`,
	}
	for _, body := range cases {
		if got, want := svc.extractImageInputSize([]byte(body)), legacyExtractImageInputSize([]byte(body)); got != want {
			t.Fatalf("body %s: got %q, legacy %q", body, got, want)
		}
	}
}
