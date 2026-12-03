package service

import (
	"crypto/sha256"
	"encoding/binary"
	"strconv"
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
