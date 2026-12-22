package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"superter/internal/version"
)

const (
	// DefaultManifestURL uses GitHub Releases static redirect assets to avoid REST API rate limits.
	DefaultManifestURL = "https://github.com/Sun23568/super-agy-terminal/releases/latest/download/manifest.json"
	DefaultSigURL      = "https://github.com/Sun23568/super-agy-terminal/releases/latest/download/manifest.json.sig"
	DefaultReleasesURL = "https://github.com/Sun23568/super-agy-terminal/releases"

	defaultCheckTimeout    = 15 * time.Second
	defaultDownloadTimeout = 5 * time.Minute
)

// ErrReadOnlyDir indicates the executable directory cannot be written by the current user.
var ErrReadOnlyDir = errors.New("当前程序目录无写入权限，请打开下载页手动替换")

// Config configures Client endpoints, proxy, and trusted verification keys.
type Config struct {
	CurrentVersion string
	ManifestURL    string
	SigURL         string
	ReleasesURL    string
	ProxyURL       string
	TrustedKeys    map[string]ed25519.PublicKey
	SkippedVersion string
	CheckTimeout   time.Duration
	// AllowInsecureForTest disables HTTPS/host-allowlist checks for httptest servers only.
	AllowInsecureForTest bool
}

// CheckResult reports the outcome of checking for a newer signed release.
type CheckResult struct {
	CurrentVersion string   `json:"currentVersion"`
	LatestVersion  string   `json:"latestVersion"`
	Available      bool     `json:"available"`
	Skipped        bool     `json:"skipped"`
	Notes          string   `json:"notes"`
	ReleaseURL     string   `json:"releaseUrl"`
	Manifest       Manifest `json:"manifest"`
}

// Progress reports streamed download bytes and total expected size.
type Progress struct {
	Downloaded int64 `json:"downloaded"`
	Total      int64 `json:"total"`
}

// Client fetches, verifies, and stages signed superTer updates.
type Client struct {
	cfg Config
}

// NewClient constructs a Client with sane defaults.
func NewClient(cfg Config) *Client {
	if strings.TrimSpace(cfg.CurrentVersion) == "" {
		cfg.CurrentVersion = version.Current()
	}
	if strings.TrimSpace(cfg.ManifestURL) == "" {
		cfg.ManifestURL = DefaultManifestURL
	}
	if strings.TrimSpace(cfg.SigURL) == "" {
		cfg.SigURL = DefaultSigURL
	}
	if strings.TrimSpace(cfg.ReleasesURL) == "" {
		cfg.ReleasesURL = DefaultReleasesURL
	}
	if cfg.CheckTimeout <= 0 {
		cfg.CheckTimeout = defaultCheckTimeout
	}
	return &Client{cfg: cfg}
}

func (c *Client) httpClient(timeout time.Duration) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if rawProxy := strings.TrimSpace(c.cfg.ProxyURL); rawProxy != "" {
		pu, err := url.Parse(rawProxy)
		if err != nil || pu.Host == "" {
			return nil, fmt.Errorf("更新代理地址无效: %q", rawProxy)
		}
		tr.Proxy = http.ProxyURL(pu)
	} else {
		tr.Proxy = http.ProxyFromEnvironment
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("重定向次数过多")
			}
			return ValidateDownloadURL(req.URL.String(), c.cfg.AllowInsecureForTest)
		},
	}, nil
}

func (c *Client) keys() (map[string]ed25519.PublicKey, error) {
	if c.cfg.TrustedKeys != nil {
		return c.cfg.TrustedKeys, nil
	}
	return LoadTrustedKeys()
}

// Check downloads manifest.json and manifest.json.sig, verifies the Ed25519 signature,
// and compares the remote semver against CurrentVersion.
func (c *Client) Check(ctx context.Context) (CheckResult, error) {
	res := CheckResult{
		CurrentVersion: c.cfg.CurrentVersion,
		ReleaseURL:     c.cfg.ReleasesURL,
	}
	keys, err := c.keys()
	if err != nil {
		return res, err
	}
	if len(keys) == 0 {
		return res, ErrNoTrustedKeys
	}
	if err := ValidateDownloadURL(c.cfg.ManifestURL, c.cfg.AllowInsecureForTest); err != nil {
		return res, err
	}
	if err := ValidateDownloadURL(c.cfg.SigURL, c.cfg.AllowInsecureForTest); err != nil {
		return res, err
	}
	hc, err := c.httpClient(c.cfg.CheckTimeout)
	if err != nil {
		return res, err
	}
	rawManifest, err := fetchSmall(ctx, hc, c.cfg.ManifestURL, MaxManifestSize)
	if err != nil {
		return res, fmt.Errorf("获取更新清单失败: %w", err)
	}
	rawSig, err := fetchSmall(ctx, hc, c.cfg.SigURL, MaxManifestSize)
	if err != nil {
		return res, fmt.Errorf("获取更新签名失败: %w", err)
	}
	m, err := VerifyManifest(rawManifest, rawSig, keys, c.cfg.AllowInsecureForTest)
	if err != nil {
		return res, err
	}
	res.Manifest = m
	res.LatestVersion = m.Version
	res.Notes = m.Notes

	if cmp, ok := version.Compare(m.Version, c.cfg.CurrentVersion); ok && cmp > 0 {
		res.Available = true
	}
	if skipped, ok := version.Normalize(c.cfg.SkippedVersion); ok && skipped == m.Version {
		res.Skipped = true
	}
	return res, nil
}

func fetchSmall(ctx context.Context, hc *http.Client, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "superTer-updater")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("响应超出大小限制 (%d bytes)", limit)
	}
	return data, nil
}

// Download streams manifest.URL into <targetExe>.new (same directory/volume),
// verifying exact byte size, SHA-256 hash, and PE "MZ" header.
func (c *Client) Download(ctx context.Context, m Manifest, targetExe string, onProgress func(Progress)) (string, error) {
	if err := ValidateDownloadURL(m.URL, c.cfg.AllowInsecureForTest); err != nil {
		return "", err
	}
	dir := filepath.Dir(targetExe)
	if err := checkWritable(dir); err != nil {
		return "", ErrReadOnlyDir
	}
	hc, err := c.httpClient(defaultDownloadTimeout)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "superTer-updater")
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载更新包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载更新包失败: HTTP %d", resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp(dir, filepath.Base(targetExe)+".new.tmp-*")
	if err != nil {
		return "", ErrReadOnlyDir
	}
	tmpPath := tmpFile.Name()
	cleanup := func() {
		_ = os.Remove(tmpPath)
	}

	hasher := sha256.New()
	var written int64
	var lastEmit time.Time
	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > MaxBinarySize || (m.Size > 0 && written > m.Size) {
				_ = tmpFile.Close()
				cleanup()
				return "", errors.New("下载文件大小超出清单声明")
			}
			if _, wErr := tmpFile.Write(buf[:n]); wErr != nil {
				_ = tmpFile.Close()
				cleanup()
				return "", wErr
			}
			_, _ = hasher.Write(buf[:n])
			if onProgress != nil && (time.Since(lastEmit) >= 120*time.Millisecond || readErr == io.EOF) {
				lastEmit = time.Now()
				onProgress(Progress{Downloaded: written, Total: m.Size})
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = tmpFile.Close()
			cleanup()
			return "", fmt.Errorf("下载流中断: %w", readErr)
		}
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		cleanup()
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		cleanup()
		return "", err
	}

	if m.Size > 0 && written != m.Size {
		cleanup()
		return "", fmt.Errorf("文件大小不匹配: got %d, want %d", written, m.Size)
	}
	gotHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotHash, m.SHA256) {
		cleanup()
		return "", fmt.Errorf("SHA-256 校验失败: got %s, want %s", gotHash, m.SHA256)
	}
	if err := VerifyPEHeader(tmpPath); err != nil {
		cleanup()
		return "", err
	}

	stagedPath := targetExe + ".new"
	_ = os.Remove(stagedPath)
	_ = os.Chmod(tmpPath, 0o755)
	if err := os.Rename(tmpPath, stagedPath); err != nil {
		cleanup()
		return "", err
	}
	if onProgress != nil {
		onProgress(Progress{Downloaded: written, Total: written})
	}
	return stagedPath, nil
}

// VerifyStaged re-verifies size, SHA-256, and PE "MZ" header on a staged binary.
func VerifyStaged(stagedPath string, m Manifest) error {
	info, err := os.Stat(stagedPath)
	if err != nil {
		return fmt.Errorf("未找到已下载的更新包: %w", err)
	}
	if m.Size > 0 && info.Size() != m.Size {
		return fmt.Errorf("暂存包大小不匹配: got %d, want %d", info.Size(), m.Size)
	}
	f, err := os.Open(stagedPath)
	if err != nil {
		return err
	}
	defer f.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return err
	}
	gotHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotHash, strings.TrimSpace(m.SHA256)) {
		return fmt.Errorf("暂存包 SHA-256 校验失败: got %s, want %s", gotHash, m.SHA256)
	}
	return VerifyPEHeader(stagedPath)
}

// VerifyPEHeader checks that path starts with the Windows PE magic bytes "MZ".
func VerifyPEHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var hdr [2]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return fmt.Errorf("读取更新包文件头失败: %w", err)
	}
	if hdr[0] != 'M' || hdr[1] != 'Z' {
		return errors.New("更新包不是有效的 Windows 可执行文件（缺少 MZ 头）")
	}
	return nil
}

func checkWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".superter-write-check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}
