//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
	"github.com/stretchr/testify/require"
)

type capturedRequest struct {
	path    string
	headers http.Header
	body    string
}

func captureServer(t *testing.T, respond func(path string) any) (*httptest.Server, func() []capturedRequest) {
	t.Helper()
	var mu sync.Mutex
	var got []capturedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, capturedRequest{path: r.URL.Path, headers: r.Header.Clone(), body: string(body)})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(respond(r.URL.Path))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []capturedRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]capturedRequest(nil), got...)
	}
}

// 期望形态取自官方 gemini-cli 0.72.0 刷新 token 的抓包（google-auth-library refreshTokenNoCache）。
func TestGeminiOAuthClientRefreshMatchesGoogleAuthLibrary(t *testing.T) {
	srv, requests := captureServer(t, func(string) any {
		return map[string]any{"access_token": "ya29.x", "expires_in": 3599, "token_type": "Bearer"}
	})
	client := &geminiOAuthClient{tokenURL: srv.URL + "/token", cfg: &config.Config{}}
	ctx := geminicli.WithDevice(context.Background(), geminicli.Device{Platform: "linux", Arch: "x64", NodeVersion: "24.11.0"})

	resp, err := client.RefreshToken(ctx, "google_one", "1//0gRT", "")
	require.NoError(t, err)
	require.Equal(t, "ya29.x", resp.AccessToken)

	got := requests()
	require.Len(t, got, 1)
	require.True(t, strings.HasPrefix(got[0].body, "refresh_token=1%2F%2F0gRT&client_id="+geminicli.GeminiCLIOAuthClientID+"&client_secret="), got[0].body)
	require.True(t, strings.HasSuffix(got[0].body, "&grant_type=refresh_token"), got[0].body)
	require.Equal(t, "google-api-nodejs-client/10.9.0", got[0].headers.Get("User-Agent"))
	require.Equal(t, "gl-node/24.11.0", got[0].headers.Get("X-Goog-Api-Client"))
	require.Equal(t, "application/x-www-form-urlencoded;charset=UTF-8", got[0].headers.Get("Content-Type"))
	require.Equal(t, "*/*", got[0].headers.Get("Accept"))
}

func TestGeminiCodeAssistManagementRequestsMatchGeminiCLI(t *testing.T) {
	srv, requests := captureServer(t, func(path string) any {
		if strings.HasSuffix(path, ":onboardUser") {
			return map[string]any{"done": true, "response": map[string]any{"cloudaicompanionProject": map[string]any{"id": "p-1"}}}
		}
		return map[string]any{"currentTier": map[string]any{"id": "free-tier"}, "cloudaicompanionProject": "p-1"}
	})
	client := &geminiCliCodeAssistClient{baseURL: srv.URL}
	ctx := context.Background()

	_, err := client.LoadCodeAssist(ctx, "ya29.at", "", nil)
	require.NoError(t, err)
	_, err = client.OnboardUser(ctx, "ya29.at", "", &geminicli.OnboardUserRequest{TierID: "free-tier", Metadata: geminicli.CoreClientMetadata("")})
	require.NoError(t, err)
	_, err = client.LoadCodeAssist(ctx, "ya29.at", "", &geminicli.LoadCodeAssistRequest{
		CloudAICompanionProject: "proj-x",
		Metadata:                geminicli.CoreClientMetadata("proj-x"),
	})
	require.NoError(t, err)

	got := requests()
	require.Len(t, got, 3)
	// 抓包：{"metadata":{"ideType":"IDE_UNSPECIFIED","platform":"PLATFORM_UNSPECIFIED","pluginType":"GEMINI"}}
	require.JSONEq(t, `{"metadata":{"ideType":"IDE_UNSPECIFIED","platform":"PLATFORM_UNSPECIFIED","pluginType":"GEMINI"}}`, got[0].body)
	require.JSONEq(t, `{"tierId":"free-tier","metadata":{"ideType":"IDE_UNSPECIFIED","platform":"PLATFORM_UNSPECIFIED","pluginType":"GEMINI"}}`, got[1].body)
	require.JSONEq(t, `{"cloudaicompanionProject":"proj-x","metadata":{"ideType":"IDE_UNSPECIFIED","platform":"PLATFORM_UNSPECIFIED","pluginType":"GEMINI","duetProject":"proj-x"}}`, got[2].body)
	for _, r := range got {
		require.Equal(t, "Bearer ya29.at", r.headers.Get("Authorization"))
		require.Equal(t, geminicli.UserAgent(geminicli.DefaultUserAgentModel, geminicli.DefaultDevice), r.headers.Get("User-Agent"))
		require.Equal(t, "gl-node/22.18.0", r.headers.Get("X-Goog-Api-Client"))
		require.Equal(t, "application/json", r.headers.Get("Accept"))
		require.NotContains(t, strings.ToLower(r.headers.Get("User-Agent")), "req/")
	}
}
