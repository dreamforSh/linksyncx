package sysutil

import (
	"os"
	"runtime"
	"strings"
)

// DeployModeEnv 显式声明部署方式，优先级高于自动探测。
// 取值 docker/container/podman/kubernetes 视为容器，binary/host/systemd 视为直接运行二进制。
// 官方镜像在 Dockerfile 里设置为 docker；探测误判时（例如在 LXC/虚拟化环境中直接跑二进制）
// 可以用它覆盖。
const DeployModeEnv = "UPDATE_DEPLOY_MODE"

// 部署方式。
const (
	DeployModeBinary = "binary"
	DeployModeDocker = "docker"
)

// DeployEnvironment 描述当前进程的运行环境。
type DeployEnvironment struct {
	// Mode 为 DeployModeDocker（容器内）或 DeployModeBinary（宿主机直接运行）。
	Mode string
	// Reason 是判定依据，仅用于日志和排查，不下发敏感信息。
	Reason string
}

// InContainer 报告是否运行在容器内。
func (e DeployEnvironment) InContainer() bool {
	return e.Mode == DeployModeDocker
}

// containerProbe 抽象探测所需的系统访问，便于单元测试覆盖每个分支。
type containerProbe struct {
	goos       string
	getenv     func(string) string
	fileExists func(string) bool
	readFile   func(string) ([]byte, error)
}

// DetectDeployEnvironment 判断当前进程是否运行在 Docker/Podman/Kubernetes 等容器中。
// 容器内的二进制位于镜像层，原地替换会在容器重建后丢失，所以调用方据此决定是否允许自更新。
func DetectDeployEnvironment() DeployEnvironment {
	return detectDeployEnvironment(containerProbe{
		goos:       runtime.GOOS,
		getenv:     os.Getenv,
		fileExists: pathExists,
		readFile:   os.ReadFile,
	})
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// cgroupContainerMarkers 出现在 /proc/1/cgroup 或 /proc/self/cgroup 中的容器运行时路径片段（cgroup v1
// 与部分 cgroup v2 配置）。不包含 lxc：LXC 系统容器通常跑完整 systemd，二进制原地替换可以正常生效。
var cgroupContainerMarkers = []string{"/docker/", "/docker-", "/kubepods", "/containerd/", "cri-containerd", "libpod"}

// mountinfoContainerMarkers 出现在 /proc/self/mountinfo 中的容器专属挂载源，覆盖 cgroup v2 下
// /proc/self/cgroup 只剩 "0::/" 的情况。
var mountinfoContainerMarkers = []string{"/docker/containers/", "/containers/storage/overlay-containers/", "/kubelet/pods/"}

func detectDeployEnvironment(p containerProbe) DeployEnvironment {
	if mode, ok := parseDeployModeOverride(p.getenv(DeployModeEnv)); ok {
		return DeployEnvironment{Mode: mode, Reason: "env:" + DeployModeEnv}
	}
	// 容器运行时只存在于 Linux；Windows/macOS 上直接运行的二进制始终可以自更新。
	if p.goos != "linux" {
		return DeployEnvironment{Mode: DeployModeBinary, Reason: "os:" + p.goos}
	}
	if p.fileExists("/.dockerenv") {
		return DeployEnvironment{Mode: DeployModeDocker, Reason: "file:/.dockerenv"}
	}
	if p.fileExists("/run/.containerenv") {
		return DeployEnvironment{Mode: DeployModeDocker, Reason: "file:/run/.containerenv"}
	}
	if strings.TrimSpace(p.getenv("KUBERNETES_SERVICE_HOST")) != "" {
		return DeployEnvironment{Mode: DeployModeDocker, Reason: "env:KUBERNETES_SERVICE_HOST"}
	}
	// podman/OCI 运行时会设置 container=podman|oci|docker；systemd-nspawn/lxc 也会设置该变量，
	// 但它们属于系统容器，可以原地更新，因此不计入。
	switch strings.ToLower(strings.TrimSpace(p.getenv("container"))) {
	case "docker", "podman", "oci":
		return DeployEnvironment{Mode: DeployModeDocker, Reason: "env:container"}
	}
	for _, path := range []string{"/proc/1/cgroup", "/proc/self/cgroup"} {
		if containsAny(p.readFile, path, cgroupContainerMarkers) {
			return DeployEnvironment{Mode: DeployModeDocker, Reason: "cgroup:" + path}
		}
	}
	if containsAny(p.readFile, "/proc/self/mountinfo", mountinfoContainerMarkers) {
		return DeployEnvironment{Mode: DeployModeDocker, Reason: "mountinfo"}
	}
	return DeployEnvironment{Mode: DeployModeBinary, Reason: "default"}
}

func parseDeployModeOverride(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "docker", "container", "podman", "kubernetes", "k8s":
		return DeployModeDocker, true
	case "binary", "host", "systemd", "bare-metal", "baremetal":
		return DeployModeBinary, true
	default:
		return "", false
	}
}

func containsAny(readFile func(string) ([]byte, error), path string, markers []string) bool {
	if readFile == nil {
		return false
	}
	data, err := readFile(path)
	if err != nil || len(data) == 0 {
		return false
	}
	content := string(data)
	for _, marker := range markers {
		if strings.Contains(content, marker) {
			return true
		}
	}
	return false
}
