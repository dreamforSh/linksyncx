//go:build unit

package service

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/sysutil"
	"github.com/stretchr/testify/require"
)

func binaryDeployEnv() sysutil.DeployEnvironment {
	return sysutil.DeployEnvironment{Mode: sysutil.DeployModeBinary, Reason: "test"}
}

func dockerDeployEnv() sysutil.DeployEnvironment {
	return sysutil.DeployEnvironment{Mode: sysutil.DeployModeDocker, Reason: "test"}
}

// updateGitHubClientCallCounter fails the test on any network-shaped call.
type updateGitHubClientCallCounter struct {
	t     *testing.T
	calls int
}

func (c *updateGitHubClientCallCounter) FetchLatestRelease(context.Context, string) (*GitHubRelease, error) {
	c.calls++
	c.t.Fatalf("FetchLatestRelease must not be called")
	return nil, nil
}

func (c *updateGitHubClientCallCounter) FetchRecentReleases(context.Context, string, int) ([]*GitHubRelease, error) {
	c.calls++
	c.t.Fatalf("FetchRecentReleases must not be called")
	return nil, nil
}

func (c *updateGitHubClientCallCounter) DownloadFile(context.Context, string, string, int64) error {
	c.calls++
	c.t.Fatalf("DownloadFile must not be called")
	return nil
}

func (c *updateGitHubClientCallCounter) FetchChecksumFile(context.Context, string) ([]byte, error) {
	c.calls++
	c.t.Fatalf("FetchChecksumFile must not be called")
	return nil, nil
}

func TestCompareCustomVersionsFourSegmentOrdering(t *testing.T) {
	// 0.2.26.1 > 0.2.26 > 0.2.25.9
	require.Greater(t, compareCustomVersions("0.2.26.1", "0.2.26"), 0)
	require.Greater(t, compareCustomVersions("0.2.26", "0.2.25.9"), 0)
	require.Greater(t, compareCustomVersions("0.2.26.1", "0.2.25.9"), 0)
	require.Less(t, compareCustomVersions("0.2.25.9", "0.2.26.1"), 0)
	require.Less(t, compareCustomVersions("0.2.26", "0.2.26.1"), 0)
	// Numeric, not lexical.
	require.Less(t, compareCustomVersions("0.2.9.1", "0.2.10.0"), 0)
	require.Less(t, compareCustomVersions("0.2.26.9", "0.2.26.10"), 0)
	// Prefixes are normalized.
	require.Zero(t, compareCustomVersions("custom-v0.2.26.1", "0.2.26.1"))
	require.Zero(t, compareCustomVersions("v0.2.26.1", "0.2.26.1"))
	require.Zero(t, compareCustomVersions("0.2.26", "0.2.26.0"))
}

func TestParseCustomTagAcceptsOnlyFourPartCustomTags(t *testing.T) {
	version, ok := parseCustomTag("custom-v0.2.26.1")
	require.True(t, ok)
	require.Equal(t, "0.2.26.1", version)

	for _, tag := range []string{
		"v0.2.26.1",            // upstream-style tag
		"0.2.26.1",             // no prefix
		"Custom-v0.2.26.1",     // wrong case
		"custom-v0.2.26",       // three segments
		"custom-v0.2.26.1.2",   // five segments
		"custom-v0.2.26.1-rc1", // pre-release suffix
		"custom-v0.2.x.1",      // non-numeric
		"custom-v",             // empty
		"custom-vv0.2.26.1",    // doubled prefix
	} {
		_, ok := parseCustomTag(tag)
		require.False(t, ok, tag)
	}
}

func TestCheckUpdateIgnoresDraftPrereleaseAndForeignTags(t *testing.T) {
	client := &updateServiceGitHubClientStub{
		recentReleases: []*GitHubRelease{
			nil,
			{TagName: "custom-v0.2.26.0", Name: "older"},
			{TagName: "custom-v0.9.0.0", Name: "draft", Draft: true},
			{TagName: "custom-v0.2.27.0", Name: "prerelease", Prerelease: true},
			{TagName: "v9.9.9", Name: "upstream"},
			{TagName: "custom-v0.3.0.0-rc1", Name: "suffixed"},
			{
				TagName:     "custom-v0.2.26.1",
				Name:        "LinkSyncX 0.2.26.1",
				Body:        "## Changes\n- item",
				PublishedAt: "2026-12-02T15:43:27Z",
				HTMLURL:     "https://github.com/dreamforSh/linksyncx/releases/tag/custom-v0.2.26.1",
			},
			{TagName: "custom-v0.2.25.9", Name: "oldest"},
		},
	}
	svc := NewUpdateService(&updateServiceCacheStub{}, client, "0.2.26", "release")
	svc.deployEnv = binaryDeployEnv()

	info, err := svc.CheckUpdate(context.Background(), true)

	require.NoError(t, err)
	require.Equal(t, "0.2.26.1", info.LatestVersion)
	require.True(t, info.HasUpdate)
	require.NotNil(t, info.ReleaseInfo)
	require.Equal(t, "LinkSyncX 0.2.26.1", info.ReleaseInfo.Name)
	require.Equal(t, "## Changes\n- item", info.ReleaseInfo.Body)
	require.Equal(t, "2026-12-02T15:43:27Z", info.ReleaseInfo.PublishedAt)
	require.Equal(t, "https://github.com/dreamforSh/linksyncx/releases/tag/custom-v0.2.26.1", info.ReleaseInfo.HTMLURL)
}

func TestCheckUpdateNoUpdateWhenCurrentIsNewer(t *testing.T) {
	client := &updateServiceGitHubClientStub{
		recentReleases: []*GitHubRelease{{TagName: "custom-v0.2.25.9"}},
	}
	svc := NewUpdateService(&updateServiceCacheStub{}, client, "0.2.26", "release")

	info, err := svc.CheckUpdate(context.Background(), true)

	require.NoError(t, err)
	require.False(t, info.HasUpdate)
}

func TestCheckUpdateReportsDeployMode(t *testing.T) {
	tests := []struct {
		name          string
		env           sysutil.DeployEnvironment
		buildType     string
		wantMode      string
		wantCanUpdate bool
	}{
		{name: "binary release", env: binaryDeployEnv(), buildType: "release", wantMode: "binary", wantCanUpdate: true},
		{name: "binary source build", env: binaryDeployEnv(), buildType: "source", wantMode: "binary", wantCanUpdate: false},
		{name: "docker release", env: dockerDeployEnv(), buildType: "release", wantMode: "docker", wantCanUpdate: true},
		{name: "docker source build", env: dockerDeployEnv(), buildType: "source", wantMode: "docker", wantCanUpdate: false},
		{name: "unknown env defaults to binary", env: sysutil.DeployEnvironment{}, buildType: "release", wantMode: "binary", wantCanUpdate: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &updateServiceGitHubClientStub{
				recentReleases: []*GitHubRelease{{TagName: "custom-v0.2.26.1"}},
			}
			cache := &updateServiceCacheStub{}
			svc := NewUpdateService(cache, client, "0.2.26.0", tt.buildType)
			svc.deployEnv = tt.env

			info, err := svc.CheckUpdate(context.Background(), true)
			require.NoError(t, err)
			require.Equal(t, tt.wantMode, info.DeployMode)
			require.Equal(t, tt.wantCanUpdate, info.CanSelfUpdate)
			require.Equal(t, "ghcr.io/dreamforsh/linksyncx", info.DockerImage)

			// Cached answers carry the live deploy mode too.
			cached, err := svc.CheckUpdate(context.Background(), false)
			require.NoError(t, err)
			require.True(t, cached.Cached)
			require.Equal(t, tt.wantMode, cached.DeployMode)
			require.Equal(t, tt.wantCanUpdate, cached.CanSelfUpdate)
		})
	}
}

// Containers keep the one-click in-place update and rollback: the request goes
// through the normal release checks instead of being rejected up front.
func TestSelfUpdateAllowedInsideContainer(t *testing.T) {
	client := &updateServiceGitHubClientStub{
		recentReleases: []*GitHubRelease{{TagName: "custom-v0.2.26.0"}, {TagName: "custom-v0.2.25.9"}},
	}
	svc := NewUpdateService(&updateServiceCacheStub{}, client, "0.2.26.0", "release")
	svc.deployEnv = dockerDeployEnv()

	require.ErrorIs(t, svc.PerformUpdate(context.Background()), ErrNoUpdateAvailable)
	require.ErrorIs(t, svc.RollbackToVersion(context.Background(), "9.9.9.9"), ErrRollbackVersionNotAllowed)
}

func TestUpdaterUserAgentNeverNamesUpstreamProject(t *testing.T) {
	cases := map[string]string{
		"0.2.26.1":       "linksyncx/0.2.26.1",
		" 0.2.26.1 ":     "linksyncx/0.2.26.1",
		"":               "linksyncx",
		"0.2.26.1-dev":   "linksyncx/0.2.26.1-dev",
		"bad version":    "linksyncx",
		"1.0\r\nX-Evil:": "linksyncx",
		"sub2api/1.0":    "linksyncx",
	}
	for version, want := range cases {
		got := UpdaterUserAgent(version)
		require.Equal(t, want, got, version)
		require.NotContains(t, strings.ToLower(got), "sub2api", version)
	}
}

func TestValidateUpdateDownloadURLWhitelist(t *testing.T) {
	allowed := []string{
		"https://github.com/dreamforSh/linksyncx/releases/download/custom-v0.2.26.1/checksums.txt",
		"https://api.github.com/repos/dreamforSh/linksyncx/releases/assets/822912364",
		"https://objects.githubusercontent.com/github-production-release-asset-2e65be/1",
		"https://release-assets.githubusercontent.com/github-production-release-asset/1384959363/x?sp=r",
		"https://RELEASE-ASSETS.githubusercontent.com/asset",
		"https://github.com:443/asset",
	}
	for _, raw := range allowed {
		require.NoError(t, ValidateUpdateDownloadURL(raw), raw)
	}

	rejected := []string{
		"http://github.com/asset",                   // plain HTTP
		"https://evil.example.com/asset",            // foreign host
		"https://github.com.evil.example.com/asset", // suffix trick
		"https://evilgithub.com/asset",              // lookalike
		"https://gist.github.com/asset",             // GitHub subdomain outside the list
		"https://raw.githubusercontent.com/x/y/z",   // not a release asset host
		"https://user:pass@github.com/asset",        // embedded credentials
		"https://api.github.com:8443/asset",         // non-default port
		"ftp://github.com/asset",                    // wrong scheme
		"://bad",                                    // unparsable
	}
	for _, raw := range rejected {
		require.Error(t, ValidateUpdateDownloadURL(raw), raw)
	}
	// A fully qualified host name (trailing dot) is the same host.
	require.NoError(t, ValidateUpdateDownloadURL("https://release-assets.githubusercontent.com./asset"))
}

func TestSelectReleaseAssetsMatchesPublishedNames(t *testing.T) {
	assets := []Asset{
		{Name: "checksums.txt"},
		{Name: "sub2api_0.2.26.1_darwin_amd64.tar.gz"},
		{Name: "sub2api_0.2.26.1_darwin_arm64.tar.gz"},
		{Name: "sub2api_0.2.26.1_linux_amd64.tar.gz"},
		{Name: "sub2api_0.2.26.1_linux_arm64.tar.gz"},
		{Name: "sub2api_0.2.26.1_windows_amd64.zip"},
		{Name: "sub2api_0.2.26.1_linux_amd64.tar.gz.sig"},
	}
	cases := map[[2]string]string{
		{"linux", "amd64"}:   "sub2api_0.2.26.1_linux_amd64.tar.gz",
		{"linux", "arm64"}:   "sub2api_0.2.26.1_linux_arm64.tar.gz",
		{"darwin", "arm64"}:  "sub2api_0.2.26.1_darwin_arm64.tar.gz",
		{"windows", "amd64"}: "sub2api_0.2.26.1_windows_amd64.zip",
	}
	for platform, want := range cases {
		archive, checksum := selectReleaseAssets(assets, platform[0], platform[1])
		require.NotNil(t, archive, platform)
		require.Equal(t, want, archive.Name)
		require.NotNil(t, checksum)
		require.Equal(t, "checksums.txt", checksum.Name)
	}
	archive, _ := selectReleaseAssets(assets, "windows", "arm64")
	require.Nil(t, archive)
}

func TestApplyReleaseAssetsRequiresChecksumManifest(t *testing.T) {
	client := &updateGitHubClientCallCounter{t: t}
	svc := NewUpdateService(&updateServiceCacheStub{}, client, "0.2.26.0", "release")
	svc.deployEnv = binaryDeployEnv()
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}

	err := svc.applyReleaseAssets(context.Background(), []Asset{{
		Name:        "sub2api_0.2.26.1_" + runtime.GOOS + "_" + runtime.GOARCH + ext,
		DownloadURL: "https://github.com/dreamforSh/linksyncx/releases/download/custom-v0.2.26.1/archive",
	}})

	require.Error(t, err)
	require.Contains(t, err.Error(), "checksums.txt")
	require.Zero(t, client.calls)
}

func TestApplyReleaseAssetsRejectsUntrustedHosts(t *testing.T) {
	client := &updateGitHubClientCallCounter{t: t}
	svc := NewUpdateService(&updateServiceCacheStub{}, client, "0.2.26.0", "release")
	svc.deployEnv = binaryDeployEnv()
	archiveName := "sub2api_0.2.26.1_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"

	err := svc.applyReleaseAssets(context.Background(), []Asset{
		{Name: archiveName, DownloadURL: "https://evil.example.com/archive"},
		{Name: "checksums.txt", DownloadURL: "https://github.com/x/checksums.txt"},
	})
	require.ErrorContains(t, err, "invalid download URL")

	err = svc.applyReleaseAssets(context.Background(), []Asset{
		{Name: archiveName, DownloadURL: "https://github.com/x/archive"},
		{Name: "checksums.txt", DownloadURL: "http://github.com/x/checksums.txt"},
	})
	require.ErrorContains(t, err, "invalid checksum URL")
	require.Zero(t, client.calls)
}

type checksumOnlyClient struct {
	updateGitHubClientCallCounter
	manifest []byte
}

func (c *checksumOnlyClient) FetchChecksumFile(context.Context, string) ([]byte, error) {
	return c.manifest, nil
}

func TestVerifyChecksumAcceptsTextAndBinaryModeManifests(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "sub2api_0.2.26.1_linux_amd64.tar.gz")
	require.NoError(t, os.WriteFile(archive, []byte("payload"), 0o600))
	sum := sha256.Sum256([]byte("payload"))
	hash := hex.EncodeToString(sum[:])

	for _, manifest := range []string{
		hash + "  sub2api_0.2.26.1_linux_amd64.tar.gz\n",
		strings.ToUpper(hash) + " *sub2api_0.2.26.1_linux_amd64.tar.gz\n",
	} {
		svc := &UpdateService{githubClient: &checksumOnlyClient{updateGitHubClientCallCounter: updateGitHubClientCallCounter{t: t}, manifest: []byte(manifest)}}
		require.NoError(t, svc.verifyChecksum(context.Background(), archive, "https://github.com/x/checksums.txt"))
	}

	bad := &UpdateService{githubClient: &checksumOnlyClient{updateGitHubClientCallCounter: updateGitHubClientCallCounter{t: t}, manifest: []byte(strings.Repeat("0", 64) + "  sub2api_0.2.26.1_linux_amd64.tar.gz\n")}}
	require.ErrorContains(t, bad.verifyChecksum(context.Background(), archive, "https://github.com/x/checksums.txt"), "checksum mismatch")

	missing := &UpdateService{githubClient: &checksumOnlyClient{updateGitHubClientCallCounter: updateGitHubClientCallCounter{t: t}, manifest: []byte(hash + "  other.tar.gz\n")}}
	require.ErrorContains(t, missing.verifyChecksum(context.Background(), archive, "https://github.com/x/checksums.txt"), "checksum not found")
}

func TestExtractBinaryFromWindowsZip(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "sub2api_0.2.26.1_windows_amd64.zip")
	f, err := os.Create(archive)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("README.md")
	require.NoError(t, err)
	_, _ = w.Write([]byte("readme"))
	w, err = zw.Create("sub2api.exe")
	require.NoError(t, err)
	_, _ = w.Write([]byte("MZ-binary"))
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())

	dest := filepath.Join(dir, "out")
	svc := &UpdateService{}
	require.NoError(t, svc.extractBinary(archive, dest))
	got, err := os.ReadFile(dest)
	require.NoError(t, err)
	require.Equal(t, "MZ-binary", string(got))
}

func TestExtractBinaryFromZipRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "evil.zip")
	f, err := os.Create(archive)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("../sub2api.exe")
	require.NoError(t, err)
	_, _ = w.Write([]byte("x"))
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())

	err = (&UpdateService{}).extractBinary(archive, filepath.Join(dir, "out"))
	require.ErrorContains(t, err, "path traversal")
}
