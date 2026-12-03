package geminicli

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
)

// 官方 Gemini CLI（npm @google/gemini-cli 0.72.0，Node 22.18.0，Windows x64）本地抓包得到的出站形态：
//
//	user-agent: GeminiCLI-tui/0.72.0/gemini-2.5-pro (win32; x64; terminal) google-api-nodejs-client/10.9.0
//	x-goog-api-client: gl-node/22.18.0
//	accept: application/json            （streamGenerateContent 为 */*）
//	accept-encoding: gzip, deflate, br
//	content-type: application/json
//
// UA 由 gemini-cli contentGenerator 拼出 `GeminiCLI-<clientName>/<version>/<model> (<platform>; <arch>; <surface>)`，
// google-auth-library 的请求拦截器再追加 `google-api-nodejs-client/<ver>` 并补 `x-goog-api-client: gl-node/<node>`。
// 交互与 -p 无头模式的 clientName 都是 "tui"，surface 未设置时为 "terminal"；model 是会话配置的模型
// （同一进程内 loadCodeAssist / retrieveUserQuota / 生成请求共用同一个 UA）。
const (
	DefaultCLIVersion            = "0.72.0"
	DefaultClientName            = "tui"
	DefaultSurface               = "terminal"
	GoogleAPINodejsClientVersion = "10.9.0"
	DefaultNodeVersion           = "22.18.0"
	// DefaultUserAgentModel 是 gemini-cli 未取得预览模型权限时 auto 解析出的模型（DEFAULT_GEMINI_MODEL），
	// 用于非生成请求（loadCodeAssist / onboardUser 等）的 UA 模型段。
	DefaultUserAgentModel = "gemini-2.5-pro"

	// CLIVersionEnv 覆盖 UA 版本段（官方 CLI 升级后无需发版即可跟进）。
	CLIVersionEnv = "GEMINI_CLI_USER_AGENT_VERSION"

	acceptJSON          = "application/json"
	acceptStream        = "*/*"
	defaultAcceptEncode = "gzip, deflate, br"
)

var (
	cliVersionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?$`)
	uaModelPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

	effectiveVersionOnce sync.Once
	effectiveVersion     string
)

// EffectiveCLIVersion 返回 UA 版本段：环境变量覆盖（需是合法版本号）优先，否则内置抓包版本。
func EffectiveCLIVersion() string {
	effectiveVersionOnce.Do(func() {
		effectiveVersion = DefaultCLIVersion
		if v := strings.TrimSpace(os.Getenv(CLIVersionEnv)); v != "" && cliVersionPattern.MatchString(v) {
			effectiveVersion = v
		}
	})
	return effectiveVersion
}

// Device 是 Gemini CLI 运行所在的设备形态：Node 的 process.platform / process.arch 与 Node 版本。
type Device struct {
	Platform    string // win32 / darwin / linux
	Arch        string // x64 / arm64
	NodeVersion string // 例如 22.18.0
}

// DefaultDevice 是抓包机器的形态；账号未分配设备时使用。
var DefaultDevice = Device{Platform: "win32", Arch: "x64", NodeVersion: DefaultNodeVersion}

// normalized 把非法或缺失的字段回退到默认设备，保证任何输入都不会产出畸形请求头。
func (d Device) normalized() Device {
	switch d.Platform {
	case "win32", "darwin", "linux":
	default:
		d.Platform = DefaultDevice.Platform
	}
	switch d.Arch {
	case "x64", "arm64":
	default:
		d.Arch = DefaultDevice.Arch
	}
	if d.Platform == "win32" {
		// 官方枚举里 Windows 只有 AMD64；Windows arm64 机器上的 Node 也多为 x64 仿真。
		d.Arch = "x64"
	}
	if !nodeVersionPattern.MatchString(d.NodeVersion) {
		d.NodeVersion = DefaultDevice.NodeVersion
	}
	return d
}

var nodeVersionPattern = regexp.MustCompile(`^\d{2}\.\d{1,2}\.\d{1,2}$`)

// ClientMetadataPlatform 返回 listExperiments 等请求 metadata.platform 使用的枚举（与 gemini-cli getPlatform 一致）。
func (d Device) ClientMetadataPlatform() string {
	d = d.normalized()
	switch d.Platform + "/" + d.Arch {
	case "darwin/x64":
		return "DARWIN_AMD64"
	case "darwin/arm64":
		return "DARWIN_ARM64"
	case "linux/x64":
		return "LINUX_AMD64"
	case "linux/arm64":
		return "LINUX_ARM64"
	case "win32/x64":
		return "WINDOWS_AMD64"
	default:
		return "PLATFORM_UNSPECIFIED"
	}
}

// UserAgentModel 把请求模型规整成 UA 模型段：去掉 "models/" 前缀，非法字符或空值回退默认模型。
func UserAgentModel(model string) string {
	model = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(model), "models/"))
	if !uaModelPattern.MatchString(model) {
		return DefaultUserAgentModel
	}
	return model
}

// UserAgent 构造官方同形 User-Agent。
func UserAgent(model string, d Device) string {
	d = d.normalized()
	return "GeminiCLI-" + DefaultClientName + "/" + EffectiveCLIVersion() + "/" + UserAgentModel(model) +
		" (" + d.Platform + "; " + d.Arch + "; " + DefaultSurface + ") google-api-nodejs-client/" + GoogleAPINodejsClientVersion
}

// APIClientHeader 构造 x-goog-api-client（google-auth-library 只写 gl-node/<node 版本>）。
func APIClientHeader(d Device) string {
	return "gl-node/" + d.normalized().NodeVersion
}

// ApplyHeaders 写入 Code Assist 请求的客户端指纹头（Authorization 由调用方设置）。
// stream 为 true 时 Accept 与官方 SSE 请求一致为 */*。
// Accept-Encoding 显式声明后 Go 不再自动解压，上游响应由 httpUpstream 统一按 Content-Encoding 解压。
func ApplyHeaders(h http.Header, model string, d Device, stream bool) {
	if h == nil {
		return
	}
	if stream {
		h.Set("Accept", acceptStream)
	} else {
		h.Set("Accept", acceptJSON)
	}
	h.Set("Accept-Encoding", defaultAcceptEncode)
	h.Set("Content-Type", "application/json")
	h.Set("User-Agent", UserAgent(model, d))
	h.Set("X-Goog-Api-Client", APIClientHeader(d))
}

type deviceContextKey struct{}

// WithDevice 把账号的出站设备放进 context，供不便改签名的 Code Assist 管理请求读取。
func WithDevice(ctx context.Context, d Device) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, deviceContextKey{}, d.normalized())
}

// DeviceFromContext 返回 context 里的设备，未设置时为默认设备。
func DeviceFromContext(ctx context.Context) Device {
	if ctx != nil {
		if d, ok := ctx.Value(deviceContextKey{}).(Device); ok {
			return d
		}
	}
	return DefaultDevice
}

// OAuthTokenHeaders 是 google-auth-library 刷新 / 交换 token（POST oauth2.googleapis.com/token）的请求头。
func OAuthTokenHeaders(d Device) map[string]string {
	return map[string]string{
		"Accept":            "*/*",
		"Accept-Encoding":   defaultAcceptEncode,
		"Content-Type":      "application/x-www-form-urlencoded;charset=UTF-8",
		"User-Agent":        "google-api-nodejs-client/" + GoogleAPINodejsClientVersion,
		"X-Goog-Api-Client": APIClientHeader(d),
	}
}

// RefreshTokenForm 按 google-auth-library refreshTokenNoCache 的字段顺序编码表单。
func RefreshTokenForm(refreshToken, clientID, clientSecret string) string {
	return encodeForm([][2]string{
		{"refresh_token", refreshToken},
		{"client_id", clientID},
		{"client_secret", clientSecret},
		{"grant_type", "refresh_token"},
	})
}

// ExchangeCodeForm 按 google-auth-library getTokenAsync 的字段顺序编码表单（ClientSecretPost）。
func ExchangeCodeForm(code, codeVerifier, redirectURI, clientID, clientSecret string) string {
	fields := [][2]string{{"client_id", clientID}}
	if codeVerifier != "" {
		fields = append(fields, [2]string{"code_verifier", codeVerifier})
	}
	fields = append(fields,
		[2]string{"code", code},
		[2]string{"grant_type", "authorization_code"},
		[2]string{"redirect_uri", redirectURI},
		[2]string{"client_secret", clientSecret},
	)
	return encodeForm(fields)
}

// encodeForm 与 WHATWG URLSearchParams 序列化一致：保留 ASCII 字母数字与 *-._，空格编码为 +，其余 %XX。
func encodeForm(fields [][2]string) string {
	var b []byte
	for i, f := range fields {
		if i > 0 {
			b = append(b, '&')
		}
		b = appendFormEscaped(b, f[0])
		b = append(b, '=')
		b = appendFormEscaped(b, f[1])
	}
	return string(b)
}

func appendFormEscaped(b []byte, s string) []byte {
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '*', c == '-', c == '.', c == '_':
			b = append(b, c)
		case c == ' ':
			b = append(b, '+')
		default:
			b = append(b, '%', hex[c>>4], hex[c&15])
		}
	}
	return b
}
