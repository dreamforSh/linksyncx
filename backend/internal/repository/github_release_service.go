package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type githubReleaseClient struct {
	httpClient         *http.Client
	downloadHTTPClient *http.Client
	updateGitHubToken  string
	// userAgent is the only identity sent upstream (linksyncx/<version>).
	userAgent string
	// enforceUpdateHosts restricts checksum/asset downloads to the GitHub release
	// hosts allowed by service.ValidateUpdateURL. Always on in production; unit
	// tests that talk to httptest servers construct the struct without it.
	enforceUpdateHosts bool
}

// maxGitHubRedirects mirrors net/http's default policy, which a custom
// CheckRedirect would otherwise drop.
const maxGitHubRedirects = 10

type githubReleaseClientError struct {
	err error
}

// NewGitHubReleaseClient 创建 GitHub Release 客户端
// proxyURL 为空时直连 GitHub，支持 http/https/socks5/socks5h 协议。
// 配置了代理但无法构建代理客户端时始终失败关闭：返回错误占位客户端，所有请求报错，
// 绝不回退直连（避免更新检查/下载暴露服务器真实出口 IP）。运行期代理不可达时请求
// 同样直接失败，不会改走直连。
// userAgent 是唯一的身份标识（service.UpdaterUserAgent），不携带实例、用户等信息。
func NewGitHubReleaseClient(proxyURL, userAgent string) service.GitHubReleaseClient {
	// 安全说明：httpclient.GetClient 的错误链（url.Parse / proxyutil）不含明文代理凭据，
	// 但仍通过 slog 仅在服务端日志记录，不会暴露给 HTTP 响应。
	sharedClient, err := httpclient.GetClient(httpclient.Options{
		Timeout:  30 * time.Second,
		ProxyURL: proxyURL,
	})
	if err != nil {
		slog.Warn("github release client init failed, all requests will fail", "service", "github_release", "error", err)
		return &githubReleaseClientError{err: fmt.Errorf("update proxy client init failed; refusing to fall back to a direct connection: %w", err)}
	}
	apiClient := cloneHTTPClient(sharedClient)
	apiClient.CheckRedirect = githubUpdateCheckRedirect(githubAPICheckRedirect(nil))

	// 下载客户端需要更长的超时时间
	downloadClient, err := httpclient.GetClient(httpclient.Options{
		Timeout:  10 * time.Minute,
		ProxyURL: proxyURL,
	})
	if err != nil {
		slog.Warn("github release download client init failed, all requests will fail", "service", "github_release", "error", err)
		return &githubReleaseClientError{err: fmt.Errorf("update proxy client init failed; refusing to fall back to a direct connection: %w", err)}
	}
	downloadClient = cloneHTTPClient(downloadClient)
	downloadClient.CheckRedirect = githubUpdateCheckRedirect(githubAPICheckRedirect(nil))

	if strings.TrimSpace(userAgent) == "" {
		userAgent = service.UpdaterUserAgent("")
	}
	return &githubReleaseClient{
		httpClient:         apiClient,
		downloadHTTPClient: downloadClient,
		updateGitHubToken:  os.Getenv("UPDATE_GITHUB_TOKEN"),
		userAgent:          userAgent,
		enforceUpdateHosts: true,
	}
}

// githubUpdateCheckRedirect only follows redirects that stay on the allowed
// GitHub release hosts over HTTPS (asset downloads 302 to
// release-assets.githubusercontent.com) and caps the hop count.
func githubUpdateCheckRedirect(next func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxGitHubRedirects {
			return fmt.Errorf("stopped after %d redirects", maxGitHubRedirects)
		}
		if err := service.ValidateUpdateURL(req.URL); err != nil {
			return fmt.Errorf("refusing redirect: %w", err)
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
}

func (c *githubReleaseClient) effectiveUserAgent() string {
	if strings.TrimSpace(c.userAgent) != "" {
		return c.userAgent
	}
	return service.UpdaterUserAgent("")
}

func cloneHTTPClient(client *http.Client) *http.Client {
	cloned := *client
	return &cloned
}

func isGitHubAPIURL(url *url.URL) bool {
	return url != nil && strings.EqualFold(url.Scheme, "https") && url.User == nil &&
		strings.EqualFold(url.Host, "api.github.com")
}

func isGitHubWebURL(url *url.URL) bool {
	return url != nil && strings.EqualFold(url.Scheme, "https") && url.User == nil &&
		strings.EqualFold(url.Host, "github.com")
}

func githubAPICheckRedirect(previous func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		// Keep the token only on GitHub itself. Asset downloads redirect to a
		// signed object URL that must not receive the credential.
		if !isGitHubAPIURL(req.URL) && !isGitHubWebURL(req.URL) {
			req.Header.Del("Authorization")
		}
		if previous != nil {
			return previous(req, via)
		}
		return nil
	}
}

func (c *githubReleaseClient) newAPIRequest(ctx context.Context, url string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", c.effectiveUserAgent())
	if c.updateGitHubToken != "" && isGitHubAPIURL(req.URL) {
		req.Header.Set("Authorization", "Bearer "+c.updateGitHubToken)
	}
	return req, nil
}

func (c *githubReleaseClientError) FetchLatestRelease(ctx context.Context, repo string) (*service.GitHubRelease, error) {
	return nil, c.err
}

func (c *githubReleaseClientError) FetchRecentReleases(ctx context.Context, repo string, perPage int) ([]*service.GitHubRelease, error) {
	return nil, c.err
}

func (c *githubReleaseClientError) DownloadFile(ctx context.Context, url, dest string, maxSize int64) error {
	return c.err
}

func (c *githubReleaseClientError) FetchChecksumFile(ctx context.Context, url string) ([]byte, error) {
	return nil, c.err
}

func (c *githubReleaseClient) FetchLatestRelease(ctx context.Context, repo string) (*service.GitHubRelease, error) {
	url := fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo)

	req, err := c.newAPIRequest(ctx, url)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API returned %d", resp.StatusCode)
	}

	var release service.GitHubRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return nil, err
	}

	return &release, nil
}

func (c *githubReleaseClient) FetchRecentReleases(ctx context.Context, repo string, perPage int) ([]*service.GitHubRelease, error) {
	if perPage <= 0 {
		perPage = 10
	}
	if perPage > 100 {
		perPage = 100 // GitHub API hard limit
	}
	url := fmt.Sprintf("https://api.github.com/repos/%s/releases?per_page=%d", repo, perPage)

	req, err := c.newAPIRequest(ctx, url)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API returned %d", resp.StatusCode)
	}

	var releases []*service.GitHubRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, err
	}

	return releases, nil
}

func (c *githubReleaseClient) DownloadFile(ctx context.Context, rawURL, dest string, maxSize int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	if err := c.checkDownloadURL(req.URL); err != nil {
		return err
	}
	c.prepareDownloadRequest(req)
	// 使用预配置的下载客户端（已包含代理配置）
	resp, err := c.downloadHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download returned %d", resp.StatusCode)
	}

	// SECURITY: Check Content-Length if available
	if resp.ContentLength > maxSize {
		return fmt.Errorf("file too large: %d bytes (max %d)", resp.ContentLength, maxSize)
	}

	out, err := os.Create(dest)
	if err != nil {
		return err
	}

	// SECURITY: Use LimitReader to enforce max download size even if Content-Length is missing/wrong
	limited := io.LimitReader(resp.Body, maxSize+1)
	written, err := io.Copy(out, limited)

	// Close file before attempting to remove (required on Windows)
	_ = out.Close()

	if err != nil {
		_ = os.Remove(dest) // Clean up partial file (best-effort)
		return err
	}

	// Check if we hit the limit (downloaded more than maxSize)
	if written > maxSize {
		_ = os.Remove(dest) // Clean up partial file (best-effort)
		return fmt.Errorf("download exceeded maximum size of %d bytes", maxSize)
	}

	return nil
}

func (c *githubReleaseClient) FetchChecksumFile(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if err := c.checkDownloadURL(req.URL); err != nil {
		return nil, err
	}
	c.prepareDownloadRequest(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}

func (c *githubReleaseClient) checkDownloadURL(u *url.URL) error {
	if !c.enforceUpdateHosts {
		return nil
	}
	return service.ValidateUpdateURL(u)
}

func (c *githubReleaseClient) prepareDownloadRequest(req *http.Request) {
	req.Header.Set("User-Agent", c.effectiveUserAgent())
	if isGitHubAPIURL(req.URL) {
		req.Header.Set("Accept", "application/octet-stream")
	}
	if c.updateGitHubToken != "" && (isGitHubAPIURL(req.URL) || isGitHubWebURL(req.URL)) {
		req.Header.Set("Authorization", "Bearer "+c.updateGitHubToken)
	}
}
