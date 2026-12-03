//go:build unit

package geminicli

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// 期望值取自官方 gemini-cli 0.72.0（Node 22.18.0，Windows x64）本地抓包。
func TestUserAgentMatchesCapturedGeminiCLI(t *testing.T) {
	require.Equal(t,
		"GeminiCLI-tui/0.72.0/gemini-2.5-pro (win32; x64; terminal) google-api-nodejs-client/10.9.0",
		UserAgent("gemini-2.5-pro", DefaultDevice))
	require.Equal(t, "gl-node/22.18.0", APIClientHeader(DefaultDevice))

	mac := Device{Platform: "darwin", Arch: "arm64", NodeVersion: "24.11.0"}
	require.Equal(t,
		"GeminiCLI-tui/0.72.0/gemini-3-pro-preview (darwin; arm64; terminal) google-api-nodejs-client/10.9.0",
		UserAgent("models/gemini-3-pro-preview", mac))
	require.Equal(t, "gl-node/24.11.0", APIClientHeader(mac))
	require.Equal(t, "DARWIN_ARM64", mac.ClientMetadataPlatform())
}

func TestUserAgentModelFallbacks(t *testing.T) {
	require.Equal(t, DefaultUserAgentModel, UserAgentModel(""))
	require.Equal(t, DefaultUserAgentModel, UserAgentModel("bad model\r\nX: y"))
	require.Equal(t, DefaultUserAgentModel, UserAgentModel("gemini/../x"))
	require.Equal(t, "gemini-2.5-flash", UserAgentModel(" models/gemini-2.5-flash "))
}

func TestDeviceNormalization(t *testing.T) {
	// Windows 只有 AMD64 枚举；非法值一律回退默认设备，不产出畸形头。
	d := Device{Platform: "win32", Arch: "arm64", NodeVersion: "22.20.0"}.normalized()
	require.Equal(t, Device{Platform: "win32", Arch: "x64", NodeVersion: "22.20.0"}, d)
	d = Device{Platform: "freebsd", Arch: "riscv", NodeVersion: "v22;x"}.normalized()
	require.Equal(t, DefaultDevice, d)
	require.Equal(t, "LINUX_AMD64", Device{Platform: "linux", Arch: "x64"}.ClientMetadataPlatform())
}

func TestApplyHeaders(t *testing.T) {
	h := http.Header{}
	ApplyHeaders(h, "gemini-2.5-pro", DefaultDevice, false)
	require.Equal(t, "application/json", h.Get("Accept"))
	require.Equal(t, "gzip, deflate, br", h.Get("Accept-Encoding"))
	require.Equal(t, "application/json", h.Get("Content-Type"))
	require.Equal(t, "gl-node/22.18.0", h.Get("X-Goog-Api-Client"))
	require.Contains(t, h.Get("User-Agent"), "GeminiCLI-tui/")

	h = http.Header{}
	ApplyHeaders(h, "gemini-2.5-pro", DefaultDevice, true)
	require.Equal(t, "*/*", h.Get("Accept"))
}

func TestDeviceContext(t *testing.T) {
	require.Equal(t, DefaultDevice, DeviceFromContext(context.Background()))
	require.Equal(t, DefaultDevice, DeviceFromContext(nil)) //nolint:staticcheck // nil ctx is tolerated on purpose
	ctx := WithDevice(context.Background(), Device{Platform: "linux", Arch: "arm64", NodeVersion: "20.19.5"})
	require.Equal(t, Device{Platform: "linux", Arch: "arm64", NodeVersion: "20.19.5"}, DeviceFromContext(ctx))
}

// 抓包：refresh_token=<rt>&client_id=681255809395-...&client_secret=<secret>&grant_type=refresh_token
func TestTokenFormsFollowGoogleAuthLibraryOrder(t *testing.T) {
	require.Equal(t,
		"refresh_token=1%2F%2F0gAB-c_d.e%7Ef&client_id=681255809395-oo8ft2oprdrnp9e3aqf6av3hmdib135j.apps.googleusercontent.com&client_secret=GOCSPX-x&grant_type=refresh_token",
		RefreshTokenForm("1//0gAB-c_d.e~f", GeminiCLIOAuthClientID, "GOCSPX-x"))
	require.Equal(t,
		"client_id=cid&code_verifier=ver&code=4%2F0Ab+c&grant_type=authorization_code&redirect_uri=https%3A%2F%2Fcodeassist.google.com%2Fauthcode&client_secret=sec",
		ExchangeCodeForm("4/0Ab c", "ver", GeminiCLIRedirectURI, "cid", "sec"))
	require.NotContains(t, ExchangeCodeForm("c", "", "r", "id", "s"), "code_verifier")

	h := OAuthTokenHeaders(DefaultDevice)
	require.Equal(t, "google-api-nodejs-client/10.9.0", h["User-Agent"])
	require.Equal(t, "gl-node/22.18.0", h["X-Goog-Api-Client"])
	require.Equal(t, "application/x-www-form-urlencoded;charset=UTF-8", h["Content-Type"])
	require.Equal(t, "*/*", h["Accept"])
}
