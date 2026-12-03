//go:build unit

package repository

import (
	"context"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// newGuardedTestClient builds the production client (redirect guard, host
// enforcement, user agent) and swaps only the network transport.
func newGuardedTestClient(t *testing.T, rt http.RoundTripper) *githubReleaseClient {
	t.Helper()
	t.Setenv("UPDATE_GITHUB_TOKEN", "")
	raw := NewGitHubReleaseClient("", service.UpdaterUserAgent("0.2.26.1"))
	client, ok := raw.(*githubReleaseClient)
	require.True(t, ok, "expected a working client, got %T", raw)
	client.httpClient.Transport = rt
	client.downloadHTTPClient.Transport = rt
	return client
}

func okResponse(req *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func redirectResponse(req *http.Request, location string) *http.Response {
	header := make(http.Header)
	header.Set("Location", location)
	return &http.Response{
		StatusCode: http.StatusFound,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    req,
	}
}

func TestGitHubReleaseClientSendsOnlyNeutralIdentity(t *testing.T) {
	var seen []*http.Request
	client := newGuardedTestClient(t, githubReleaseRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		seen = append(seen, req)
		if strings.HasSuffix(req.URL.Path, "/releases") {
			return okResponse(req, "[]"), nil
		}
		return okResponse(req, "data"), nil
	}))

	_, err := client.FetchRecentReleases(context.Background(), "dreamforSh/linksyncx", 10)
	require.NoError(t, err)
	_, err = client.FetchLatestRelease(context.Background(), "dreamforSh/linksyncx")
	require.Error(t, err) // "data" is not JSON; only the request shape matters here
	require.NoError(t, client.DownloadFile(context.Background(), "https://api.github.com/repos/dreamforSh/linksyncx/releases/assets/1", filepath.Join(t.TempDir(), "a"), 100))
	_, err = client.FetchChecksumFile(context.Background(), "https://github.com/dreamforSh/linksyncx/releases/download/custom-v0.2.26.1/checksums.txt")
	require.NoError(t, err)

	require.Len(t, seen, 4)
	for _, req := range seen {
		require.Equal(t, "linksyncx/0.2.26.1", req.Header.Get("User-Agent"), req.URL.String())
		for name, values := range req.Header {
			require.Contains(t, []string{"Accept", "User-Agent"}, name, "unexpected header on %s", req.URL)
			for _, value := range values {
				require.NotContains(t, strings.ToLower(value), "sub2api")
			}
		}
		require.NotContains(t, strings.ToLower(req.URL.String()), "sub2api")
	}
}

func TestGitHubReleaseClientDefaultUserAgentIsNeutral(t *testing.T) {
	t.Setenv("UPDATE_GITHUB_TOKEN", "")
	client, ok := NewGitHubReleaseClient("", "").(*githubReleaseClient)
	require.True(t, ok)
	require.Equal(t, "linksyncx", client.effectiveUserAgent())
	require.Equal(t, "linksyncx", (&githubReleaseClient{}).effectiveUserAgent())
}

func TestGitHubReleaseClientRejectsUntrustedDownloadHosts(t *testing.T) {
	calls := 0
	client := newGuardedTestClient(t, githubReleaseRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return okResponse(req, "x"), nil
	}))

	for _, raw := range []string{
		"https://evil.example.com/sub2api.tar.gz",
		"http://github.com/x/checksums.txt",
		"https://github.com.evil.example.com/x",
		"https://raw.githubusercontent.com/x/y/z",
	} {
		require.Error(t, client.DownloadFile(context.Background(), raw, filepath.Join(t.TempDir(), "x"), 100), raw)
		_, err := client.FetchChecksumFile(context.Background(), raw)
		require.Error(t, err, raw)
	}
	require.Zero(t, calls, "untrusted URLs must be rejected before any request is sent")
}

func TestGitHubReleaseClientFollowsReleaseAssetRedirect(t *testing.T) {
	t.Setenv("UPDATE_GITHUB_TOKEN", "")
	var hosts []string
	var assetAuth string
	client := newGuardedTestClient(t, githubReleaseRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		hosts = append(hosts, req.URL.Host)
		if req.URL.Host == "api.github.com" {
			return redirectResponse(req, "https://release-assets.githubusercontent.com/github-production-release-asset/1/abc?sig=x"), nil
		}
		assetAuth = req.Header.Get("Authorization")
		return okResponse(req, "archive"), nil
	}))
	client.updateGitHubToken = "update-secret"

	require.NoError(t, client.DownloadFile(context.Background(), "https://api.github.com/repos/dreamforSh/linksyncx/releases/assets/7", filepath.Join(t.TempDir(), "a"), 100))
	require.Equal(t, []string{"api.github.com", "release-assets.githubusercontent.com"}, hosts)
	require.Empty(t, assetAuth, "the GitHub token must not follow the redirect to the signed asset host")
}

func TestGitHubReleaseClientRefusesRedirectOffWhitelist(t *testing.T) {
	var hosts []string
	client := newGuardedTestClient(t, githubReleaseRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		hosts = append(hosts, req.URL.Host)
		if req.URL.Host == "github.com" {
			return redirectResponse(req, "https://evil.example.com/payload"), nil
		}
		return okResponse(req, "payload"), nil
	}))

	err := client.DownloadFile(context.Background(), "https://github.com/x/releases/download/v/a.tar.gz", filepath.Join(t.TempDir(), "a"), 100)
	require.ErrorContains(t, err, "refusing redirect")
	_, err = client.FetchChecksumFile(context.Background(), "https://github.com/x/releases/download/v/checksums.txt")
	require.ErrorContains(t, err, "refusing redirect")
	require.Equal(t, []string{"github.com", "github.com"}, hosts)
}

func TestGitHubReleaseClientCapsRedirectHops(t *testing.T) {
	calls := 0
	client := newGuardedTestClient(t, githubReleaseRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return redirectResponse(req, "https://github.com/loop"), nil
	}))

	err := client.DownloadFile(context.Background(), "https://github.com/loop", filepath.Join(t.TempDir(), "a"), 100)
	require.ErrorContains(t, err, "redirects")
	require.Equal(t, maxGitHubRedirects, calls)
}

func TestGitHubReleaseClientFailsClosedOnInvalidProxy(t *testing.T) {
	for _, proxyURL := range []string{"ftp://127.0.0.1:21", "127.0.0.1:7890", "http://[::1"} {
		client := NewGitHubReleaseClient(proxyURL, "linksyncx/test")
		_, isErrClient := client.(*githubReleaseClientError)
		require.True(t, isErrClient, "proxy %q must yield the fail-closed client, got %T", proxyURL, client)

		_, err := client.FetchRecentReleases(context.Background(), "dreamforSh/linksyncx", 10)
		require.ErrorContains(t, err, "refusing to fall back to a direct connection")
		require.Error(t, client.DownloadFile(context.Background(), "https://github.com/x", filepath.Join(t.TempDir(), "a"), 10))
		_, err = client.FetchChecksumFile(context.Background(), "https://github.com/x")
		require.Error(t, err)
		_, err = client.FetchLatestRelease(context.Background(), "dreamforSh/linksyncx")
		require.Error(t, err)
	}
}

func TestGitHubReleaseClientUnreachableProxyDoesNotGoDirect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("local listeners are not permitted in this environment: %v", err)
	}
	deadProxy := "http://" + ln.Addr().String()
	require.NoError(t, ln.Close())

	client := NewGitHubReleaseClient(deadProxy, "linksyncx/test")
	_, isErrClient := client.(*githubReleaseClientError)
	require.False(t, isErrClient)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err = client.FetchRecentReleases(ctx, "dreamforSh/linksyncx", 1)
	require.Error(t, err)
	// The failure comes from dialing the proxy, i.e. no direct connection was tried.
	require.ErrorContains(t, err, "proxyconnect")
}
