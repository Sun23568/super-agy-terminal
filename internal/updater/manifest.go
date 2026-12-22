package updater

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"superter/internal/version"
)

const (
	// MaxManifestSize caps manifest.json and manifest.json.sig downloads.
	MaxManifestSize = 256 * 1024
	// MaxBinarySize caps superTer.exe downloads.
	MaxBinarySize = 128 * 1024 * 1024
)

// AllowedHosts limits download and redirect origins for GitHub Releases assets.
var AllowedHosts = map[string]struct{}{
	"github.com":                          {},
	"objects.githubusercontent.com":       {},
	"release-assets.githubusercontent.com": {},
}

// Manifest describes one signed release artifact.
type Manifest struct {
	Version     string `json:"version"`
	PublishedAt string `json:"publishedAt,omitempty"`
	URL         string `json:"url"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	Notes       string `json:"notes,omitempty"`
}

// SignatureFile wraps a detached Ed25519 signature over raw manifest.json bytes.
type SignatureFile struct {
	KeyID     string `json:"keyId"`
	Algorithm string `json:"algorithm"`
	Signature string `json:"signature"`
}

// SignManifest signs raw manifest bytes using keyID and an Ed25519 private key.
func SignManifest(rawManifest []byte, keyID string, priv ed25519.PrivateKey) ([]byte, error) {
	keyID = strings.TrimSpace(keyID)
	if keyID == "" {
		return nil, errors.New("keyId 不能为空")
	}
	if len(priv) != ed25519.PrivateKeySize {
		return nil, errors.New("无效的 Ed25519 私钥")
	}
	sig := ed25519.Sign(priv, rawManifest)
	sf := SignatureFile{
		KeyID:     keyID,
		Algorithm: "ed25519",
		Signature: base64.StdEncoding.EncodeToString(sig),
	}
	return json.MarshalIndent(sf, "", "  ")
}

// VerifyManifest verifies rawSig over exact rawManifest bytes and validates manifest fields.
func VerifyManifest(rawManifest, rawSig []byte, keys map[string]ed25519.PublicKey, allowInsecure bool) (Manifest, error) {
	if len(keys) == 0 {
		return Manifest{}, ErrNoTrustedKeys
	}
	var sf SignatureFile
	if err := json.Unmarshal(rawSig, &sf); err != nil {
		return Manifest{}, fmt.Errorf("签名文件解析失败: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(sf.Algorithm), "ed25519") {
		return Manifest{}, fmt.Errorf("不支持的签名算法: %q", sf.Algorithm)
	}
	pub, ok := keys[strings.TrimSpace(sf.KeyID)]
	if !ok {
		return Manifest{}, fmt.Errorf("未知的签名公钥 keyId: %q", sf.KeyID)
	}
	sigBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sf.Signature))
	if err != nil {
		return Manifest{}, fmt.Errorf("签名 base64 解码失败: %w", err)
	}
	if len(sigBytes) != ed25519.SignatureSize {
		return Manifest{}, fmt.Errorf("签名长度错误: got %d, want %d", len(sigBytes), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, rawManifest, sigBytes) {
		return Manifest{}, errors.New("更新清单 Ed25519 验签未通过")
	}

	var m Manifest
	if err := json.Unmarshal(rawManifest, &m); err != nil {
		return Manifest{}, fmt.Errorf("更新清单解析失败: %w", err)
	}
	normVer, ok := version.Normalize(m.Version)
	if !ok {
		return Manifest{}, fmt.Errorf("更新清单版本号无效: %q", m.Version)
	}
	m.Version = normVer
	m.SHA256 = strings.ToLower(strings.TrimSpace(m.SHA256))
	if len(m.SHA256) != 64 {
		return Manifest{}, fmt.Errorf("更新清单 SHA-256 长度无效: %d", len(m.SHA256))
	}
	if _, err := hex.DecodeString(m.SHA256); err != nil {
		return Manifest{}, fmt.Errorf("更新清单 SHA-256 格式无效: %w", err)
	}
	if m.Size <= 0 || m.Size > MaxBinarySize {
		return Manifest{}, fmt.Errorf("更新清单文件大小异常: %d", m.Size)
	}
	if err := ValidateDownloadURL(m.URL, allowInsecure); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// ValidateDownloadURL checks HTTPS scheme and host allowlist (unless allowInsecure is enabled in tests).
func ValidateDownloadURL(rawURL string, allowInsecure bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return fmt.Errorf("无效的下载地址: %q", rawURL)
	}
	if allowInsecure {
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("不支持的协议: %q", u.Scheme)
		}
		return nil
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("更新地址必须使用 HTTPS: %q", rawURL)
	}
	host := strings.ToLower(u.Hostname())
	if _, ok := AllowedHosts[host]; !ok {
		return fmt.Errorf("更新地址域名不在白名单内: %q", host)
	}
	return nil
}
