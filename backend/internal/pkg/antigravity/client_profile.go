package antigravity

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// 客户端形态：网关对上游呈现成哪一种官方 Antigravity 客户端。
//
//   - cli（默认）：官方 Antigravity CLI（agy）。实抓 agy 1.5.22（2026-12-03，假 ADC 凭据 + 本地 MITM）：
//     UA = antigravity/cli/<ver> (aidev_client; os_type=<goos>; arch=<goarch>; cl=<CL>; auth_method=<方式>)，
//     普通 Google 登录的 auth_method 为 consumer（CLI 日志 authMethod=consumer）。请求头集合与顺序、
//     loadCodeAssist 请求体（只有 ideType）、ALPN（cloudcode 只报 http/1.1）、TLS ClientHello 与 App 相同。
//   - app：Antigravity 桌面应用（Hub）的 language server，实抓 2.37.0：UA = antigravity/hub/<ver> (...; cl=<CL>)，
//     生成请求带 labels。该形态的上下文上限为 AppContextTokenLimit。
const (
	ClientProfileCLI = "cli"
	ClientProfileApp = "app"
)

// AppContextTokenLimit 是 App 形态的上下文上限（512k token，按 Google 的二进制计法 512×1024）。
const AppContextTokenLimit = 512 * 1024

// NormalizeClientProfile 规范化客户端形态，未知值返回空串。
func NormalizeClientProfile(profile string) string {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case ClientProfileCLI:
		return ClientProfileCLI
	case ClientProfileApp, "hub", "desktop":
		return ClientProfileApp
	default:
		return ""
	}
}

type clientProfileKey struct{}

// WithClientProfile 把客户端形态放进出站 context；非法值忽略（按默认 CLI 处理）。
func WithClientProfile(ctx context.Context, profile string) context.Context {
	normalized := NormalizeClientProfile(profile)
	if normalized == "" {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, clientProfileKey{}, normalized)
}

// ClientProfileFromContext 返回出站请求的客户端形态，未设置时为 CLI。
func ClientProfileFromContext(ctx context.Context) string {
	if ctx != nil {
		if profile, ok := ctx.Value(clientProfileKey{}).(string); ok && profile != "" {
			return profile
		}
	}
	return ClientProfileCLI
}

const (
	// DefaultCLIVersion 是 CLI 形态默认呈现的 agy 版本（本机官方安装实抓）。
	DefaultCLIVersion = "1.5.22"
	// AntigravityCLIVersionEnv / AntigravityCLIBuildEnv 覆盖 CLI 形态的版本号与构建号（升级到新版本时一起设置）。
	AntigravityCLIVersionEnv = "ANTIGRAVITY_CLI_USER_AGENT_VERSION"
	AntigravityCLIBuildEnv   = "ANTIGRAVITY_CLI_USER_AGENT_CL"
	// cliConsumerAuthMethod 是普通 Google 账号登录时 UA 里的 auth_method（ADC 登录为 adc）。
	cliConsumerAuthMethod = "consumer"
)

// knownCLIBuildChangelists 是已实抓 agy 版本的构建号（UA 里的 cl=）。
var knownCLIBuildChangelists = map[string]string{
	"1.5.22": "1034017464",
}

var (
	cliVersion        = DefaultCLIVersion
	cliBuildOverride  string
	cliUserAgentCache = map[[2]string]string{}
)

func init() {
	if v := NormalizeUserAgentVersion(os.Getenv(AntigravityCLIVersionEnv)); v != "" {
		cliVersion = v
	}
	if cl := strings.TrimSpace(os.Getenv(AntigravityCLIBuildEnv)); buildChangelistPattern.MatchString(cl) {
		cliBuildOverride = cl
	}
	for _, device := range [][2]string{{"windows", "amd64"}, {"darwin", "arm64"}, {"darwin", "amd64"}, {"linux", "amd64"}, {"linux", "arm64"}} {
		cliUserAgentCache[device] = formatCLIUserAgent(cliVersion, device[0], device[1])
	}
}

// CLIVersion 返回 CLI 形态当前呈现的 agy 版本。
func CLIVersion() string { return cliVersion }

func cliBuildChangelist(version string) string {
	if cliBuildOverride != "" {
		return cliBuildOverride
	}
	if cl, ok := knownCLIBuildChangelists[version]; ok {
		return cl
	}
	return knownCLIBuildChangelists[DefaultCLIVersion]
}

func formatCLIUserAgent(version, goos, goarch string) string {
	return fmt.Sprintf("antigravity/cli/%s (aidev_client; os_type=%s; arch=%s; cl=%s; auth_method=%s)",
		version, goos, goarch, cliBuildChangelist(version), cliConsumerAuthMethod)
}

// cliUserAgent 返回 CLI 形态的 UA（官方设备组合预先算好，其余现算）。
func cliUserAgent(goos, goarch string) string {
	if goos == "" || goarch == "" {
		goos, goarch = "windows", "amd64"
	}
	if ua, ok := cliUserAgentCache[[2]string{goos, goarch}]; ok {
		return ua
	}
	return formatCLIUserAgent(cliVersion, goos, goarch)
}
