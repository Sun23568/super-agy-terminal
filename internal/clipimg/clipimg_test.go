package clipimg

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var (
	samplePNG  = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0}
	sampleJPEG = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0}
	sampleGIF  = []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")
	sampleBMP  = []byte{'B', 'M', 0x1E, 0, 0, 0, 0, 0, 0, 0, 0x1A, 0, 0, 0}
	sampleWebP = []byte("RIFF\x18\x00\x00\x00WEBPVP8 \x0C\x00\x00\x00")
)

func TestSaveSuccessAndMagicByteExtension(t *testing.T) {
	dir := t.TempDir()
	fixed := time.Date(2026, 12, 3, 20, 15, 30, 123_000_000, time.Local)
	fakeWSL := func(p string) (string, error) { return "/mnt/c/clip/" + filepath.Base(p), nil }

	// Declared image/png but actual JPEG magic bytes -> must save with .jpg extension.
	res, err := Save(dir, "image/png", base64.StdEncoding.EncodeToString(sampleJPEG), func() time.Time { return fixed }, fakeWSL)
	if err != nil {
		t.Fatalf("Save JPEG unexpected error: %v", err)
	}
	base := filepath.Base(res.WinPath)
	re := regexp.MustCompile(`^clip-20261203-201530-123-[0-9a-f]{8}\.jpg$`)
	if !re.MatchString(base) {
		t.Fatalf("filename %q does not match expected pattern", base)
	}
	if res.WSLPath != "/mnt/c/clip/"+base || res.Size != int64(len(sampleJPEG)) {
		t.Fatalf("unexpected SavedImage: %+v", res)
	}
	gotBytes, err := os.ReadFile(res.WinPath)
	if err != nil || !bytes.Equal(gotBytes, sampleJPEG) {
		t.Fatalf("file content mismatch: err=%v len=%d", err, len(gotBytes))
	}

	cases := []struct {
		raw []byte
		ext string
	}{
		{samplePNG, ".png"},
		{sampleJPEG, ".jpg"},
		{sampleGIF, ".gif"},
		{sampleBMP, ".bmp"},
		{sampleWebP, ".webp"},
	}
	for _, tc := range cases {
		got, err := Save(dir, "", base64.StdEncoding.EncodeToString(tc.raw), func() time.Time { return fixed }, fakeWSL)
		if err != nil {
			t.Fatalf("Save(%s) failed: %v", tc.ext, err)
		}
		if !strings.HasSuffix(got.WinPath, tc.ext) {
			t.Fatalf("Save(%s) path = %q, want suffix %s", tc.ext, got.WinPath, tc.ext)
		}
	}
}

func TestSaveValidationAndNoOrphanTempFiles(t *testing.T) {
	dir := t.TempDir()
	now := func() time.Time { return time.Date(2026, 12, 3, 20, 0, 0, 0, time.Local) }
	fakeWSL := func(p string) (string, error) { return "/mnt/c/" + filepath.Base(p), nil }

	if _, err := Save(dir, "image/png", "", now, fakeWSL); err == nil {
		t.Fatal("expected error for empty base64")
	}
	if _, err := Save(dir, "image/png", "!!!not-base64!!!", now, fakeWSL); err == nil {
		t.Fatal("expected error for invalid base64")
	}
	if _, err := Save(dir, "image/png", base64.StdEncoding.EncodeToString([]byte("hello plain text")), now, fakeWSL); err == nil {
		t.Fatal("expected error for non-image bytes")
	}
	oversizeB64 := strings.Repeat("A", base64.StdEncoding.EncodedLen(MaxImageBytes+1))
	if _, err := Save(dir, "image/png", oversizeB64, now, fakeWSL); err == nil {
		t.Fatal("expected error for oversize image")
	}

	failWSL := func(string) (string, error) { return "", errors.New("bad drive") }
	if _, err := Save(dir, "image/png", base64.StdEncoding.EncodeToString(samplePNG), now, failWSL); err == nil {
		t.Fatal("expected error when toWSL fails")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 leftover files, got %d", len(entries))
	}
}

func TestCleanupAgeCountTempAndNonMatchingEntries(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	writeAged := func(name string, age time.Duration) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-age)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
		return p
	}

	subDir := filepath.Join(dir, "clip-subdir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	userFile := writeAged("notes.png", 30*24*time.Hour)
	recentTmp := writeAged(".tmp-recent", 10*time.Minute)
	staleTmp := writeAged(".tmp-stale", 2*time.Hour)
	expiredClip := writeAged("clip-expired.png", 8*24*time.Hour)
	keepOldestOverCap := writeAged("clip-1.png", 3*time.Hour)
	keepMid := writeAged("clip-2.png", 2*time.Hour)
	keepNewest := writeAged("clip-3.png", 1*time.Hour)

	if err := Cleanup(dir, now, DefaultMaxAge, 2); err != nil {
		t.Fatalf("Cleanup unexpected error: %v", err)
	}

	mustExist := []string{subDir, userFile, recentTmp, keepMid, keepNewest}
	for _, p := range mustExist {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("expected %s to exist, got err=%v", filepath.Base(p), err)
		}
	}
	mustGone := []string{staleTmp, expiredClip, keepOldestOverCap}
	for _, p := range mustGone {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %s to be removed, got err=%v", filepath.Base(p), err)
		}
	}

	if err := Cleanup(filepath.Join(dir, "missing"), now, DefaultMaxAge, 200); err != nil {
		t.Fatalf("Cleanup(missing) = %v, want nil", err)
	}
}

func TestCleanupContinuesAfterRemoveError(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for _, name := range []string{"clip-a.png", "clip-b.png"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-10 * 24 * time.Hour)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	var attempted []string
	err := cleanupWith(dir, now, DefaultMaxAge, 200, func(path string) error {
		attempted = append(attempted, filepath.Base(path))
		if filepath.Base(path) == "clip-a.png" {
			return errors.New("file locked")
		}
		return os.Remove(path)
	})
	if err != nil {
		t.Fatalf("cleanupWith returned error: %v", err)
	}
	if len(attempted) != 2 {
		t.Fatalf("attempted = %v, want both files attempted", attempted)
	}
	if _, err := os.Stat(filepath.Join(dir, "clip-b.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("clip-b.png should still be removed after clip-a.png error")
	}
}
