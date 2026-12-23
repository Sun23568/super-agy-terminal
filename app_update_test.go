package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"superter/internal/state"
	"superter/internal/updater"
)

func TestGetUpdateMetaReflectsStateAndKeys(t *testing.T) {
	a := NewApp()
	a.st = state.State{
		UpdateProxy:    "http://127.0.0.1:7897",
		SkippedVersion: "0.2.0",
	}
	close(a.ready)

	oldID, oldPub := updater.DefaultKeyID, updater.DefaultPublicKey
	oldTrusted := updater.TrustedPublicKeys
	updater.DefaultKeyID, updater.DefaultPublicKey = "", ""
	updater.TrustedPublicKeys = map[string]string{}
	defer func() {
		updater.DefaultKeyID, updater.DefaultPublicKey = oldID, oldPub
		updater.TrustedPublicKeys = oldTrusted
	}()

	meta := a.GetUpdateMeta()
	if meta.Version == "" || meta.ReleasesURL == "" {
		t.Fatalf("unexpected empty version or releasesURL: %#v", meta)
	}
	if meta.Proxy != "http://127.0.0.1:7897" || meta.SkippedVersion != "0.2.0" {
		t.Fatalf("state fields not reflected: %#v", meta)
	}
	if meta.KeyConfigured || len(meta.KeyIDs) != 0 {
		t.Fatalf("expected unconfigured keys when empty, got %#v", meta)
	}
}

func TestPeriodicBackgroundUpdateCheckAndDedup(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("MZ-dummy"))

	var mu sync.Mutex
	var manifestBytes, sigBytes []byte
	var checks atomic.Int32

	var srvURL string
	setVersion := func(ver string) {
		m := updater.Manifest{
			Version: ver,
			URL:     srvURL + "/superTer.exe",
			SHA256:  hex.EncodeToString(sum[:]),
			Size:    8,
		}
		raw, _ := json.Marshal(m)
		sig, _ := updater.SignManifest(raw, "k-test", priv)
		mu.Lock()
		manifestBytes, sigBytes = raw, sig
		mu.Unlock()
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		mb, sb := manifestBytes, sigBytes
		mu.Unlock()
		switch r.URL.Path {
		case "/manifest.json":
			checks.Add(1)
			_, _ = w.Write(mb)
		case "/manifest.json.sig":
			_, _ = w.Write(sb)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL
	setVersion("0.2.0")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var emittedMu sync.Mutex
	var emitted []string
	a := NewApp()
	a.ctx = ctx
	close(a.ready)
	a.updateCheckDelay = 15 * time.Millisecond
	a.updateCheckInterval = 25 * time.Millisecond
	a.updateClient = updater.NewClient(updater.Config{
		CurrentVersion:       "0.1.0",
		ManifestURL:          srvURL + "/manifest.json",
		SigURL:               srvURL + "/manifest.json.sig",
		TrustedKeys:          map[string]ed25519.PublicKey{"k-test": pub},
		AllowInsecureForTest: true,
	})
	a.emitFn = func(event string, payload any) {
		if event != "update:available" {
			return
		}
		if st, ok := payload.(UpdateStatus); ok {
			emittedMu.Lock()
			emitted = append(emitted, st.LatestVersion)
			emittedMu.Unlock()
		}
	}

	a.startBackgroundUpdateCheck()

	// Wait for at least 3 polls while remote stays on 0.2.0.
	deadline := time.Now().Add(2 * time.Second)
	for checks.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if checks.Load() < 3 {
		t.Fatalf("expected >= 3 periodic checks, got %d", checks.Load())
	}
	emittedMu.Lock()
	if len(emitted) != 1 || emitted[0] != "0.2.0" {
		emittedMu.Unlock()
		t.Fatalf("expected single deduped emit for 0.2.0, got %v", emitted)
	}
	emittedMu.Unlock()

	// Bump remote to 0.3.0 and ensure periodic poll emits again.
	setVersion("0.3.0")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		emittedMu.Lock()
		done := len(emitted) == 2
		emittedMu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	emittedMu.Lock()
	defer emittedMu.Unlock()
	if len(emitted) != 2 || emitted[1] != "0.3.0" {
		t.Fatalf("expected second emit for 0.3.0, got %v", emitted)
	}
}
