package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testKeyPair(t *testing.T) (string, ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return "k-test", pub, priv
}

func TestVerifyManifestSecurity(t *testing.T) {
	keyID, pub, priv := testKeyPair(t)
	keys := map[string]ed25519.PublicKey{keyID: pub}
	sum := sha256.Sum256([]byte("MZ-dummy"))
	m := Manifest{
		Version: "1.2.3",
		URL:     "https://github.com/Sun23568/super-agy-terminal/releases/download/v1.2.3/superTer.exe",
		SHA256:  hex.EncodeToString(sum[:]),
		Size:    8,
	}
	raw, _ := json.Marshal(m)
	sig, err := SignManifest(raw, keyID, priv)
	if err != nil {
		t.Fatal(err)
	}

	got, err := VerifyManifest(raw, sig, keys, false)
	if err != nil {
		t.Fatalf("VerifyManifest failed: %v", err)
	}
	if got.Version != "1.2.3" {
		t.Fatalf("got version %q", got.Version)
	}

	// Empty key set fails closed.
	if _, err := VerifyManifest(raw, sig, nil, false); !errors.Is(err, ErrNoTrustedKeys) {
		t.Fatalf("expected ErrNoTrustedKeys, got %v", err)
	}

	// Tampered manifest fails signature check.
	tampered := strings.Replace(string(raw), "1.2.3", "1.2.4", 1)
	if _, err := VerifyManifest([]byte(tampered), sig, keys, false); err == nil {
		t.Fatal("expected tampered manifest to fail verification")
	}

	// Unknown keyId fails.
	otherSig, _ := SignManifest(raw, "k-other", priv)
	if _, err := VerifyManifest(raw, otherSig, keys, false); err == nil {
		t.Fatal("expected unknown keyId to fail")
	}

	// Disallowed host fails.
	badHost := m
	badHost.URL = "https://evil.example.com/superTer.exe"
	badRaw, _ := json.Marshal(badHost)
	badSig, _ := SignManifest(badRaw, keyID, priv)
	if _, err := VerifyManifest(badRaw, badSig, keys, false); err == nil {
		t.Fatal("expected disallowed host to fail")
	}

	// Plain HTTP fails when allowInsecure is false.
	httpURL := m
	httpURL.URL = "http://github.com/Sun23568/super-agy-terminal/releases/download/v1.2.3/superTer.exe"
	httpRaw, _ := json.Marshal(httpURL)
	httpSig, _ := SignManifest(httpRaw, keyID, priv)
	if _, err := VerifyManifest(httpRaw, httpSig, keys, false); err == nil {
		t.Fatal("expected http URL to fail")
	}
}

func TestCheckAndDownloadFlow(t *testing.T) {
	keyID, pub, priv := testKeyPair(t)
	payload := append([]byte("MZ"), make([]byte, 128)...)
	sum := sha256.Sum256(payload)

	var srvURL string
	var manifestBytes, sigBytes []byte
	servePayload := payload

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			w.Write(manifestBytes)
		case "/manifest.json.sig":
			w.Write(sigBytes)
		case "/superTer.exe":
			w.Write(servePayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	m := Manifest{
		Version: "0.2.0",
		URL:     srvURL + "/superTer.exe",
		SHA256:  hex.EncodeToString(sum[:]),
		Size:    int64(len(payload)),
		Notes:   "test release",
	}
	manifestBytes, _ = json.Marshal(m)
	sigBytes, _ = SignManifest(manifestBytes, keyID, priv)

	client := NewClient(Config{
		CurrentVersion:       "0.1.0",
		ManifestURL:          srvURL + "/manifest.json",
		SigURL:               srvURL + "/manifest.json.sig",
		TrustedKeys:          map[string]ed25519.PublicKey{keyID: pub},
		SkippedVersion:       "0.2.0",
		AllowInsecureForTest: true,
	})

	chk, err := client.Check(context.Background())
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !chk.Available || !chk.Skipped || chk.LatestVersion != "0.2.0" {
		t.Fatalf("unexpected check result: %#v", chk)
	}

	// Dev build should not report available update.
	devClient := NewClient(Config{
		CurrentVersion:       "dev",
		ManifestURL:          srvURL + "/manifest.json",
		SigURL:               srvURL + "/manifest.json.sig",
		TrustedKeys:          map[string]ed25519.PublicKey{keyID: pub},
		AllowInsecureForTest: true,
	})
	devChk, err := devClient.Check(context.Background())
	if err != nil {
		t.Fatalf("dev Check failed: %v", err)
	}
	if devChk.Available {
		t.Fatal("dev build should not auto-flag update as available")
	}

	// Successful download writes <exe>.new with verified hash and MZ header.
	dir := t.TempDir()
	target := filepath.Join(dir, "superTer.exe")
	if err := os.WriteFile(target, []byte("MZold"), 0o755); err != nil {
		t.Fatal(err)
	}
	var gotProgress bool
	staged, err := client.Download(context.Background(), chk.Manifest, target, func(p Progress) {
		if p.Downloaded > 0 {
			gotProgress = true
		}
	})
	if err != nil {
		t.Fatalf("Download failed: %v", err)
	}
	if staged != target+".new" || !gotProgress {
		t.Fatalf("unexpected staged=%q progress=%v", staged, gotProgress)
	}
	if err := VerifyStaged(staged, chk.Manifest); err != nil {
		t.Fatalf("VerifyStaged failed: %v", err)
	}

	// Corrupted binary fails SHA-256 verification and cleans up temp file.
	servePayload = append([]byte("MZ"), make([]byte, 128)...)
	servePayload[5] = 0xFF
	if _, err := client.Download(context.Background(), chk.Manifest, target, nil); err == nil {
		t.Fatal("expected checksum mismatch error")
	}

	// Non-PE payload with matching hash fails MZ check.
	nonPE := []byte("<html>not exe</html>")
	nonPESum := sha256.Sum256(nonPE)
	servePayload = nonPE
	nonPEManifest := Manifest{
		Version: "0.2.0",
		URL:     srvURL + "/superTer.exe",
		SHA256:  hex.EncodeToString(nonPESum[:]),
		Size:    int64(len(nonPE)),
	}
	if _, err := client.Download(context.Background(), nonPEManifest, target, nil); err == nil {
		t.Fatal("expected missing MZ header error")
	}
}

func TestApplyUpdateSwapRollbackAndGuards(t *testing.T) {
	dir := t.TempDir()
	otherDir := t.TempDir()
	target := filepath.Join(dir, "superTer.exe")
	staged := filepath.Join(dir, "superTer.exe.new")
	backup := target + ".old"
	helper := filepath.Join(dir, HelperFileName)

	os.WriteFile(target, []byte("MZold"), 0o755)
	os.WriteFile(staged, []byte("MZnew"), 0o755)
	os.WriteFile(helper, []byte("MZhelper"), 0o755)

	// Cross-directory staging must be rejected.
	err := ApplyUpdate(ApplyOptions{
		TargetPath: target,
		StagedPath: filepath.Join(otherDir, "superTer.exe.new"),
	})
	if err == nil {
		t.Fatal("expected cross-directory rejection")
	}

	// Successful swap invokes wait, replaces target, keeps backup, and launches new exe.
	waited := false
	var launchedExe string
	var launchedArgs []string
	err = ApplyUpdate(ApplyOptions{
		TargetPath:   target,
		StagedPath:   staged,
		BackupPath:   backup,
		OldPID:       12345,
		SelfExe:      helper,
		SwapAttempts: 2,
		SwapDelay:    5 * time.Millisecond,
		WaitPIDFn: func(pid int, _ time.Duration) error {
			waited = pid == 12345
			return nil
		},
		LaunchFn: func(exe string, args []string) error {
			launchedExe = exe
			launchedArgs = args
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ApplyUpdate failed: %v", err)
	}
	if !waited || launchedExe != target || len(launchedArgs) != 2 || launchedArgs[0] != "--cleanup-updater" {
		t.Fatalf("unexpected callbacks: waited=%v exe=%q args=%v", waited, launchedExe, launchedArgs)
	}
	gotNew, _ := os.ReadFile(target)
	gotOld, _ := os.ReadFile(backup)
	if string(gotNew) != "MZnew" || string(gotOld) != "MZold" {
		t.Fatalf("unexpected contents: target=%q backup=%q", gotNew, gotOld)
	}

	// Launch failure rolls back target to old binary and retries launching old binary.
	os.WriteFile(staged, []byte("MZbroken"), 0o755)
	calls := 0
	err = ApplyUpdate(ApplyOptions{
		TargetPath:   target,
		StagedPath:   staged,
		BackupPath:   backup,
		SwapAttempts: 1,
		SwapDelay:    time.Millisecond,
		LaunchFn: func(exe string, _ []string) error {
			calls++
			if calls == 1 {
				return errors.New("boom")
			}
			return nil
		},
	})
	if err == nil || calls != 2 {
		t.Fatalf("expected rollback with 2 launch attempts, err=%v calls=%d", err, calls)
	}
	restored, _ := os.ReadFile(target)
	if string(restored) != "MZnew" { // previous target before broken swap
		t.Fatalf("expected rolled-back target MZnew, got %q", restored)
	}

	// CleanupUpdater refuses files outside HelperFileName or exeDir.
	other := filepath.Join(dir, "keep.txt")
	os.WriteFile(other, []byte("keep"), 0o644)
	CleanupUpdater(other, dir)
	if _, err := os.Stat(other); err != nil {
		t.Fatal("CleanupUpdater must not delete unrelated file")
	}
	CleanupUpdater(helper, dir)
	if _, err := os.Stat(helper); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("CleanupUpdater should delete helper binary")
	}
}
