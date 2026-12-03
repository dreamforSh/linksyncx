package service

import (
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"sync/atomic"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
)

// Antigravity 设备收敛：同一账号的所有出站请求固定呈现同一台设备。
//
// 管理员钉住的设备画像（credentials.device_os / device_arch）优先；未钉住时按账号确定性派生一台设备，
// 分布与 claudeDeviceShapes 一致（Mac 为主，Linux / Windows 次之），而不是所有账号都呈现 windows/amd64。
// 派生只依赖账号 ID 与创建时间，跨进程、跨实例、重启后都稳定，并与 TLS 模板 OS 选择保持一致。

// AntigravityEffectiveDeviceProfile 返回出站实际使用的设备：钉住的画像优先，否则按账号派生。
// 非 Antigravity OAuth / setup-token 账号返回空画像（调用方保持默认 windows/amd64）。
func (a *Account) AntigravityEffectiveDeviceProfile() DeviceProfile {
	if pinned := a.AntigravityDeviceProfile(); pinned.OS != "" {
		return pinned
	}
	if a == nil || !a.IsAntigravityOAuthOrSetupToken() {
		return DeviceProfile{}
	}
	return derivedAntigravityDeviceProfile(a)
}

// derivedAntigravityDeviceProfile 用账号种子在加权设备表里确定性地挑一台设备。
func derivedAntigravityDeviceProfile(a *Account) DeviceProfile {
	seed := antigravityDeviceSeed(a)
	sum := sha256.Sum256([]byte("antigravity-device-shape:v1:" + seed))
	shape := pickWeightedDeviceDeterministic(claudeDeviceShapes, binary.BigEndian.Uint64(sum[:8]))
	return DeviceProfile{OS: shape.os, Arch: shape.arch}
}

// antigravityDeviceSeed 是账号级稳定种子：账号 ID + 创建时间（纳秒）。账号重建（新 ID）才会换设备。
func antigravityDeviceSeed(a *Account) string {
	if a == nil {
		return ""
	}
	seed := strconv.FormatInt(a.ID, 10)
	if !a.CreatedAt.IsZero() {
		seed += ":" + strconv.FormatInt(a.CreatedAt.UTC().UnixNano(), 10)
	}
	return seed
}

func pickWeightedDeviceDeterministic[T any](choices []weightedDeviceChoice[T], roll uint64) T {
	total := 0
	for _, c := range choices {
		total += c.weight
	}
	if total <= 0 {
		return choices[len(choices)-1].value
	}
	n := int(roll % uint64(total))
	for _, c := range choices {
		if n < c.weight {
			return c.value
		}
		n -= c.weight
	}
	return choices[len(choices)-1].value
}

// AntigravityClientProfileExtraKey 是账号级客户端形态（cli / app）的 Extra 键；未设置时用全局默认。
const AntigravityClientProfileExtraKey = "antigravity_client_profile"

// defaultAntigravityClientProfile 来自 gateway.antigravity_client_profile（默认 cli），启动时设置。
var defaultAntigravityClientProfile atomic.Value // string

// SetDefaultAntigravityClientProfile 设置全局默认客户端形态；非法值回退 CLI。
func SetDefaultAntigravityClientProfile(profile string) {
	normalized := antigravity.NormalizeClientProfile(profile)
	if normalized == "" {
		normalized = antigravity.ClientProfileCLI
	}
	defaultAntigravityClientProfile.Store(normalized)
}

// AntigravityClientProfile 返回账号对上游呈现的客户端形态：账号级设置优先，其次全局默认（CLI）。
func (a *Account) AntigravityClientProfile() string {
	if a != nil && a.Extra != nil {
		if raw, ok := a.Extra[AntigravityClientProfileExtraKey].(string); ok {
			if profile := antigravity.NormalizeClientProfile(raw); profile != "" {
				return profile
			}
		}
	}
	if profile, ok := defaultAntigravityClientProfile.Load().(string); ok && profile != "" {
		return profile
	}
	return antigravity.ClientProfileCLI
}

// AntigravityContextTokenLimit 返回账号形态的上下文上限；0 表示不额外限制（沿用模型自身上限）。
func (a *Account) AntigravityContextTokenLimit() int {
	if a.AntigravityClientProfile() == antigravity.ClientProfileApp {
		return antigravity.AppContextTokenLimit
	}
	return 0
}
