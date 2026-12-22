package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"superter/internal/updater"
	"superter/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = cmdKeygen(os.Args[2:])
	case "sign":
		err = cmdSign(os.Args[2:])
	case "verify":
		err = cmdVerify(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "release-sign: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: release-sign <keygen|sign|verify> [flags]")
}

func cmdKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	keyID := fs.String("key-id", "k-"+time.Now().UTC().Format("20060102"), "key identifier")
	if err := fs.Parse(args); err != nil {
		return err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	fmt.Printf("KEY_ID=%s\n", *keyID)
	fmt.Printf("PUBLIC_KEY=%s\n", base64.StdEncoding.EncodeToString(pub))
	fmt.Printf("PRIVATE_KEY=%s\n", base64.StdEncoding.EncodeToString(priv.Seed()))
	return nil
}

func cmdSign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	ver := fs.String("version", "", "semantic version (e.g. 0.2.0)")
	filePath := fs.String("file", "", "path to built superTer.exe")
	dlURL := fs.String("url", "", "HTTPS download URL for the asset")
	notes := fs.String("notes", "", "release notes text")
	outDir := fs.String("out-dir", ".", "output directory for manifest.json and manifest.json.sig")
	keyID := fs.String("key-id", os.Getenv("SUPERTER_UPDATE_KEY_ID"), "keyId matching trusted public key")
	privB64 := os.Getenv("SUPERTER_UPDATE_PRIVATE_KEY")
	if err := fs.Parse(args); err != nil {
		return err
	}
	normVer, ok := version.Normalize(*ver)
	if !ok {
		return fmt.Errorf("invalid version %q", *ver)
	}
	if strings.TrimSpace(*keyID) == "" || strings.TrimSpace(privB64) == "" {
		return fmt.Errorf("SUPERTER_UPDATE_KEY_ID and SUPERTER_UPDATE_PRIVATE_KEY are required")
	}
	if err := updater.ValidateDownloadURL(*dlURL, false); err != nil {
		return err
	}
	priv, err := updater.ParsePrivateKey(privB64)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(*filePath)
	if err != nil {
		return err
	}
	if len(data) < 2 || data[0] != 'M' || data[1] != 'Z' {
		return fmt.Errorf("file %s is missing PE MZ header", *filePath)
	}
	sum := sha256.Sum256(data)
	m := updater.Manifest{
		Version:     normVer,
		PublishedAt: time.Now().UTC().Format(time.RFC3339),
		URL:         strings.TrimSpace(*dlURL),
		SHA256:      hex.EncodeToString(sum[:]),
		Size:        int64(len(data)),
		Notes:       strings.TrimSpace(*notes),
	}
	rawManifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	rawSig, err := updater.SignManifest(rawManifest, *keyID, priv)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*outDir, "manifest.json"), rawManifest, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*outDir, "manifest.json.sig"), rawSig, 0o644); err != nil {
		return err
	}
	fmt.Printf("Signed %s (%d bytes, sha256=%s) with keyId=%s\n", normVer, len(data), m.SHA256, *keyID)
	return nil
}

func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "manifest.json", "manifest.json path")
	sigPath := fs.String("sig", "manifest.json.sig", "manifest.json.sig path")
	keyID := fs.String("key-id", os.Getenv("SUPERTER_UPDATE_KEY_ID"), "trusted keyId")
	pubB64 := fs.String("pub", os.Getenv("SUPERTER_UPDATE_PUBLIC_KEY"), "base64 Ed25519 public key")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rawManifest, err := os.ReadFile(*manifestPath)
	if err != nil {
		return err
	}
	rawSig, err := os.ReadFile(*sigPath)
	if err != nil {
		return err
	}
	pub, err := updater.ParsePublicKey(*pubB64)
	if err != nil {
		return err
	}
	m, err := updater.VerifyManifest(rawManifest, rawSig, map[string]ed25519.PublicKey{strings.TrimSpace(*keyID): pub}, false)
	if err != nil {
		return err
	}
	fmt.Printf("Verified version=%s size=%d sha256=%s\n", m.Version, m.Size, m.SHA256)
	return nil
}
