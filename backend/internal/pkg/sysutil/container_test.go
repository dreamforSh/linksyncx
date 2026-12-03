//go:build unit

package sysutil

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeContainerHost struct {
	goos  string
	env   map[string]string
	files map[string]string // path -> content; presence means the path exists
}

func (h fakeContainerHost) probe() containerProbe {
	return containerProbe{
		goos:   h.goos,
		getenv: func(key string) string { return h.env[key] },
		fileExists: func(path string) bool {
			_, ok := h.files[path]
			return ok
		},
		readFile: func(path string) ([]byte, error) {
			content, ok := h.files[path]
			if !ok {
				return nil, errors.New("not found")
			}
			return []byte(content), nil
		},
	}
}

func TestDetectDeployEnvironmentBranches(t *testing.T) {
	hostCgroup := map[string]string{
		"/proc/1/cgroup":       "0::/init.scope\n",
		"/proc/self/cgroup":    "0::/system.slice/sub2api.service\n",
		"/proc/self/mountinfo": "22 1 8:1 / / rw,relatime - ext4 /dev/sda1 rw\n",
	}
	tests := []struct {
		name       string
		host       fakeContainerHost
		wantMode   string
		wantReason string
	}{
		{
			name:       "plain linux host with systemd",
			host:       fakeContainerHost{goos: "linux", files: hostCgroup},
			wantMode:   DeployModeBinary,
			wantReason: "default",
		},
		{
			name:       "windows never counts as container",
			host:       fakeContainerHost{goos: "windows", files: map[string]string{"/.dockerenv": ""}},
			wantMode:   DeployModeBinary,
			wantReason: "os:windows",
		},
		{
			name:       "docker marker file",
			host:       fakeContainerHost{goos: "linux", files: map[string]string{"/.dockerenv": ""}},
			wantMode:   DeployModeDocker,
			wantReason: "file:/.dockerenv",
		},
		{
			name:       "podman marker file",
			host:       fakeContainerHost{goos: "linux", files: map[string]string{"/run/.containerenv": ""}},
			wantMode:   DeployModeDocker,
			wantReason: "file:/run/.containerenv",
		},
		{
			name:       "kubernetes service env",
			host:       fakeContainerHost{goos: "linux", env: map[string]string{"KUBERNETES_SERVICE_HOST": "10.0.0.1"}},
			wantMode:   DeployModeDocker,
			wantReason: "env:KUBERNETES_SERVICE_HOST",
		},
		{
			name:       "oci container env",
			host:       fakeContainerHost{goos: "linux", env: map[string]string{"container": "podman"}},
			wantMode:   DeployModeDocker,
			wantReason: "env:container",
		},
		{
			name:       "lxc system container stays binary",
			host:       fakeContainerHost{goos: "linux", env: map[string]string{"container": "lxc"}, files: hostCgroup},
			wantMode:   DeployModeBinary,
			wantReason: "default",
		},
		{
			name: "cgroup v1 docker path",
			host: fakeContainerHost{goos: "linux", files: map[string]string{
				"/proc/1/cgroup": "12:memory:/docker/3f1e2d\n",
			}},
			wantMode:   DeployModeDocker,
			wantReason: "cgroup:/proc/1/cgroup",
		},
		{
			name: "kubepods cgroup",
			host: fakeContainerHost{goos: "linux", files: map[string]string{
				"/proc/self/cgroup": "0::/kubepods/burstable/pod1/abc\n",
			}},
			wantMode:   DeployModeDocker,
			wantReason: "cgroup:/proc/self/cgroup",
		},
		{
			name: "cgroup v2 docker detected via mountinfo",
			host: fakeContainerHost{goos: "linux", files: map[string]string{
				"/proc/1/cgroup":       "0::/\n",
				"/proc/self/mountinfo": "600 590 8:1 /var/lib/docker/containers/abc/resolv.conf /etc/resolv.conf rw - ext4 /dev/sda1 rw\n",
			}},
			wantMode:   DeployModeDocker,
			wantReason: "mountinfo",
		},
		{
			name: "explicit binary override beats container markers",
			host: fakeContainerHost{goos: "linux", env: map[string]string{DeployModeEnv: "binary"}, files: map[string]string{
				"/.dockerenv": "",
			}},
			wantMode:   DeployModeBinary,
			wantReason: "env:" + DeployModeEnv,
		},
		{
			name:       "explicit docker override (set by the official image)",
			host:       fakeContainerHost{goos: "linux", env: map[string]string{DeployModeEnv: " Docker "}},
			wantMode:   DeployModeDocker,
			wantReason: "env:" + DeployModeEnv,
		},
		{
			name:       "unknown override value is ignored",
			host:       fakeContainerHost{goos: "linux", env: map[string]string{DeployModeEnv: "maybe"}, files: map[string]string{"/.dockerenv": ""}},
			wantMode:   DeployModeDocker,
			wantReason: "file:/.dockerenv",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectDeployEnvironment(tt.host.probe())
			require.Equal(t, tt.wantMode, got.Mode)
			require.Equal(t, tt.wantReason, got.Reason)
			require.Equal(t, tt.wantMode == DeployModeDocker, got.InContainer())
		})
	}
}
