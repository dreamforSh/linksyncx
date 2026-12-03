//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type clientProfileCaptureUpstream struct {
	hotpathUpstreamStub
	headers http.Header
	body    []byte
}

func (s *clientProfileCaptureUpstream) Do(req *http.Request, proxyURL string, accountID int64, concurrency int) (*http.Response, error) {
	s.headers = req.Header.Clone()
	s.body, _ = io.ReadAll(req.Body)
	req.Body = io.NopCloser(bytes.NewReader(s.body))
	return s.hotpathUpstreamStub.Do(req, proxyURL, accountID, concurrency)
}

func forwardGeminiWithProfile(t *testing.T, profile string, body []byte) (*clientProfileCaptureUpstream, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	antigravity.RecordModelEnums(&antigravity.FetchAvailableModelsResponse{Models: map[string]antigravity.ModelInfo{"gemini-3-flash": {Model: "MODEL_PLACEHOLDER_M18"}}})
	up := &clientProfileCaptureUpstream{hotpathUpstreamStub: hotpathUpstreamStub{sse: hotpathSSE(1)}}
	svc := &AntigravityGatewayService{settingService: hotpathService(nil).settingService, tokenProvider: &AntigravityTokenProvider{}, httpUpstream: up}
	account := hotpathAccount()
	if profile != "" {
		account.Extra = map[string]any{AntigravityClientProfileExtraKey: profile}
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/antigravity/v1beta/models/gemini-3-flash:streamGenerateContent", bytes.NewReader(body))
	_, _ = svc.ForwardGemini(context.Background(), c, account, "gemini-3-flash", "streamGenerateContent", true, body, false)
	return up, w
}

func TestAntigravityClientProfileDefaultsToCLI(t *testing.T) {
	up, _ := forwardGeminiWithProfile(t, "", []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	if ua := up.headers.Get("User-Agent"); !strings.HasPrefix(ua, "antigravity/cli/"+antigravity.CLIVersion()+" (aidev_client; ") || !strings.HasSuffix(ua, "; auth_method=consumer)") {
		t.Fatalf("default profile must present the CLI user agent, got %q", ua)
	}
	// agy 1.5.23 实抓：CLI 同样发送 labels，trajectory_source 为 CLI。
	if got := gjson.GetBytes(up.body, "request.labels.trajectory_source").String(); got != "CORTEX_TRAJECTORY_SOURCE_CLI" {
		t.Fatalf("CLI profile must send labels with the CLI trajectory source, got %q body=%s", got, up.body)
	}
	if gjson.GetBytes(up.body, "request.labels.model_enum").String() != "MODEL_PLACEHOLDER_M18" {
		t.Fatalf("CLI labels must carry the model enum, body=%s", up.body)
	}
	if !strings.HasPrefix(gjson.GetBytes(up.body, "requestId").String(), "agent/") {
		t.Fatalf("unexpected requestId %q", gjson.GetBytes(up.body, "requestId").String())
	}
}

func TestAntigravityAppProfileKeepsHubFingerprint(t *testing.T) {
	up, _ := forwardGeminiWithProfile(t, antigravity.ClientProfileApp, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	if ua := up.headers.Get("User-Agent"); !strings.HasPrefix(ua, "antigravity/hub/") || strings.Contains(ua, "auth_method") {
		t.Fatalf("app profile must present the Hub user agent, got %q", ua)
	}
	if gjson.GetBytes(up.body, "request.labels.model_enum").String() != "MODEL_PLACEHOLDER_M18" {
		t.Fatalf("app profile must send labels, body=%s", up.body)
	}
	if got := gjson.GetBytes(up.body, "request.labels.trajectory_source").String(); got != "CORTEX_TRAJECTORY_SOURCE_INTERACTIVE_CASCADE" {
		t.Fatalf("app profile trajectory source = %q", got)
	}
}

func TestAntigravityAppProfileRejectsOver512K(t *testing.T) {
	huge := `{"contents":[{"role":"user","parts":[{"text":"` + strings.Repeat("word ", 600_000) + `"}]}]}`
	up, w := forwardGeminiWithProfile(t, antigravity.ClientProfileApp, []byte(huge))
	if up.calls.Load() != 0 {
		t.Fatal("over-limit request must not reach the upstream")
	}
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "exceeds the maximum number of tokens allowed (524288)") {
		t.Fatalf("unexpected response %d %s", w.Code, w.Body.String())
	}
	// CLI 形态不额外限制，同一请求照常转发。
	upCLI, _ := forwardGeminiWithProfile(t, "", []byte(huge))
	if upCLI.calls.Load() != 1 {
		t.Fatal("CLI profile must forward the request (no extra context cap)")
	}
}

func TestAntigravityClientProfileResolution(t *testing.T) {
	t.Cleanup(func() { SetDefaultAntigravityClientProfile("cli") })
	acc := &Account{Platform: PlatformAntigravity}
	if acc.AntigravityClientProfile() != antigravity.ClientProfileCLI || acc.AntigravityContextTokenLimit() != 0 {
		t.Fatal("default must be CLI without an extra context cap")
	}
	SetDefaultAntigravityClientProfile("app")
	if acc.AntigravityClientProfile() != antigravity.ClientProfileApp || acc.AntigravityContextTokenLimit() != 512*1024 {
		t.Fatal("global default app must apply")
	}
	acc.Extra = map[string]any{AntigravityClientProfileExtraKey: "cli"}
	if acc.AntigravityClientProfile() != antigravity.ClientProfileCLI {
		t.Fatal("account-level setting must override the global default")
	}
}
