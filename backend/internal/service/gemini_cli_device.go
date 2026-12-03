package service

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
)

// Gemini CLI 设备收敛：Gemini OAuth（Code Assist / Google One）账号的所有出站请求固定呈现同一台设备，
// 不同账号呈现不同设备，而不是整个账号池共用抓包机器的 win32/x64 + Node 22.18.0。
//
// 管理员钉住的设备画像（credentials.device_os / device_arch，与 Antigravity 同一组取值）优先；
// 未钉住时按账号 ID + 创建时间确定性派生（分布同 claudeDeviceShapes）。Node 版本总是按账号派生。

// geminiCLINodeVersions 是 gemini-cli（engines: node >= 20）用户常见的 Node LTS 版本。
var geminiCLINodeVersions = []weightedDeviceChoice[string]{
	{10, "20.19.5"},
	{25, "22.18.0"},
	{15, "22.19.0"},
	{15, "22.20.0"},
	{15, "24.10.0"},
	{20, "24.11.0"},
}

// GeminiCLIDeviceProfile 返回 Gemini OAuth 账号钉住的设备画像；未钉住或组合不合法时返回零值。
func (a *Account) GeminiCLIDeviceProfile() DeviceProfile {
	if a == nil || a.Platform != PlatformGemini || !a.IsOAuth() {
		return DeviceProfile{}
	}
	osName := canonicalDeviceValue(a.GetCredential(credKeyDeviceOS), claudeDeviceOSValues)
	arch := canonicalDeviceValue(a.GetCredential(credKeyDeviceArch), claudeDeviceArchValues)
	if _, _, platform := antigravityGoDevice(osName, arch); platform == "" {
		return DeviceProfile{}
	}
	return DeviceProfile{OS: osName, Arch: arch}
}

// GeminiCLIDevice 返回账号出站使用的 Gemini CLI 设备；非 Gemini OAuth 账号返回默认设备。
func (a *Account) GeminiCLIDevice() geminicli.Device {
	if a == nil || a.Platform != PlatformGemini || !a.IsOAuth() {
		return geminicli.DefaultDevice
	}
	seed := antigravityDeviceSeed(a)
	p := a.GeminiCLIDeviceProfile()
	if p.OS == "" {
		sum := sha256.Sum256([]byte("gemini-cli-device-shape:v1:" + seed))
		shape := pickWeightedDeviceDeterministic(claudeDeviceShapes, binary.BigEndian.Uint64(sum[:8]))
		p = DeviceProfile{OS: shape.os, Arch: shape.arch}
	}
	nodeSum := sha256.Sum256([]byte("gemini-cli-node-version:v1:" + seed))
	return geminicli.Device{
		Platform:    geminiNodePlatform(p.OS),
		Arch:        p.Arch,
		NodeVersion: pickWeightedDeviceDeterministic(geminiCLINodeVersions, binary.BigEndian.Uint64(nodeSum[:8])),
	}
}

func geminiNodePlatform(osName string) string {
	switch osName {
	case "MacOS":
		return "darwin"
	case "Linux":
		return "linux"
	default:
		return "win32"
	}
}

// withGeminiCLIDevice 把账号设备放进 context（Code Assist 管理请求读取）。
func withGeminiCLIDevice(ctx context.Context, account *Account) context.Context {
	return geminicli.WithDevice(ctx, account.GeminiCLIDevice())
}

// geminiCodeAssistIdentitySeed 是 session_id 派生的账号种子：同一对话在不同账号上呈现不同会话。
func geminiCodeAssistIdentitySeed(account *Account) string {
	if account == nil {
		return ""
	}
	return strconv.FormatInt(account.ID, 10)
}
