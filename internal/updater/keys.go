package updater

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// DefaultKeyID and DefaultPublicKey can be injected at build time via -ldflags
// (public key only; never embed private keys).
var (
	DefaultKeyID     = ""
	DefaultPublicKey = ""
)

// TrustedPublicKeys maps keyId -> Ed25519 public key (base64 standard encoding)
// for key rotation. Keep private keys exclusively in GitHub Actions Secrets or
// offline storage.
var TrustedPublicKeys = map[string]string{
	"k-20261223": "6oS+HCXRzeP32LAOFUhrjjTQicRC3Zu3THQj/lyR84o=",
}

// ErrNoTrustedKeys indicates no Ed25519 public key is compiled into this build.
var ErrNoTrustedKeys = errors.New("未配置更新验签公钥，已拒绝自动更新")

// LoadTrustedKeys resolves TrustedPublicKeys plus any build-time injected public key.
func LoadTrustedKeys() (map[string]ed25519.PublicKey, error) {
	out := make(map[string]ed25519.PublicKey, len(TrustedPublicKeys)+1)
	for id, b64 := range TrustedPublicKeys {
		id = strings.TrimSpace(id)
		b64 = strings.TrimSpace(b64)
		if id == "" || b64 == "" {
			continue
		}
		pub, err := ParsePublicKey(b64)
		if err != nil {
			return nil, fmt.Errorf("公钥 %q 无效: %w", id, err)
		}
		out[id] = pub
	}
	if id, b64 := strings.TrimSpace(DefaultKeyID), strings.TrimSpace(DefaultPublicKey); id != "" && b64 != "" {
		pub, err := ParsePublicKey(b64)
		if err != nil {
			return nil, fmt.Errorf("内置公钥 %q 无效: %w", id, err)
		}
		out[id] = pub
	}
	return out, nil
}

// ParsePublicKey decodes a base64-encoded Ed25519 public key.
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, err
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("公钥长度错误: got %d, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// ParsePrivateKey decodes a base64-encoded Ed25519 private key (seed or full key).
func ParsePrivateKey(b64 string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, err
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	default:
		return nil, fmt.Errorf("私钥长度错误: got %d, want %d or %d", len(raw), ed25519.SeedSize, ed25519.PrivateKeySize)
	}
}
