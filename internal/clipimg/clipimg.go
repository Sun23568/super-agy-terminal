package clipimg

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"superter/internal/paths"
)

const (
	MaxImageBytes   = 20 * 1024 * 1024
	DefaultMaxAge   = 7 * 24 * time.Hour
	DefaultMaxFiles = 200
	TempMaxAge      = time.Hour
)

type SavedImage struct {
	WinPath string `json:"winPath"`
	WSLPath string `json:"wslPath"`
	Size    int64  `json:"size"`
}

var mimeToExt = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/webp": ".webp",
	"image/gif":  ".gif",
	"image/bmp":  ".bmp",
}

func Save(
	dir string,
	mimeType string,
	dataBase64 string,
	now func() time.Time,
	toWSL func(string) (string, error),
) (SavedImage, error) {
	_ = mimeType
	clean := strings.TrimSpace(dataBase64)
	if clean == "" {
		return SavedImage{}, errors.New("图片数据为空")
	}
	// Quick upper bound check before decoding base64 into memory.
	// Standard base64 encodes 3 bytes into 4 chars; DecodedLen may overshoot by up to 2 bytes for padding.
	if base64.StdEncoding.DecodedLen(len(clean)) > MaxImageBytes+2 {
		return SavedImage{}, errors.New("图片超过 20 MB 上限")
	}
	raw, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return SavedImage{}, fmt.Errorf("图片数据解码失败：%w", err)
	}
	if len(raw) == 0 {
		return SavedImage{}, errors.New("图片数据为空")
	}
	if len(raw) > MaxImageBytes {
		return SavedImage{}, errors.New("图片超过 20 MB 上限")
	}

	detected := http.DetectContentType(raw)
	ext, ok := mimeToExt[detected]
	if !ok {
		return SavedImage{}, fmt.Errorf("不支持的图片格式：%s", detected)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return SavedImage{}, fmt.Errorf("创建剪贴板目录失败：%w", err)
	}

	if now == nil {
		now = time.Now
	}
	if toWSL == nil {
		toWSL = paths.WinToWSL
	}

	randHex, err := randomHex(4)
	if err != nil {
		return SavedImage{}, fmt.Errorf("生成文件名失败：%w", err)
	}
	ts := now()
	name := fmt.Sprintf("clip-%s-%03d-%s%s", ts.Format("20060102-150405"), ts.Nanosecond()/1e6, randHex, ext)
	finalPath := filepath.Join(dir, name)
	tmpPath := filepath.Join(dir, ".tmp-"+randHex)

	if err := writeAtomically(tmpPath, finalPath, raw); err != nil {
		return SavedImage{}, fmt.Errorf("保存剪贴板图片失败：%w", err)
	}

	wslPath, err := toWSL(finalPath)
	if err != nil {
		_ = os.Remove(finalPath)
		return SavedImage{}, fmt.Errorf("换算 WSL 路径失败：%w", err)
	}

	return SavedImage{
		WinPath: finalPath,
		WSLPath: wslPath,
		Size:    int64(len(raw)),
	}, nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func writeAtomically(tmpPath, finalPath string, data []byte) error {
	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func Cleanup(dir string, now time.Time, maxAge time.Duration, maxFiles int) error {
	return cleanupWith(dir, now, maxAge, maxFiles, os.Remove)
}

type clipEntry struct {
	path    string
	name    string
	modTime time.Time
}

func cleanupWith(dir string, now time.Time, maxAge time.Duration, maxFiles int, removeFn func(string) error) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if removeFn == nil {
		removeFn = os.Remove
	}

	var clips []clipEntry
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		fullPath := filepath.Join(dir, name)
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if strings.HasPrefix(name, ".tmp-") {
			if now.Sub(info.ModTime()) > TempMaxAge {
				_ = removeFn(fullPath)
			}
			continue
		}
		if !strings.HasPrefix(name, "clip-") {
			continue
		}
		if maxAge > 0 && now.Sub(info.ModTime()) > maxAge {
			_ = removeFn(fullPath)
			continue
		}
		clips = append(clips, clipEntry{
			path:    fullPath,
			name:    name,
			modTime: info.ModTime(),
		})
	}

	if maxFiles >= 0 && len(clips) > maxFiles {
		sort.Slice(clips, func(i, j int) bool {
			if !clips[i].modTime.Equal(clips[j].modTime) {
				return clips[i].modTime.Before(clips[j].modTime)
			}
			return clips[i].name < clips[j].name
		})
		for _, c := range clips[:len(clips)-maxFiles] {
			_ = removeFn(c.path)
		}
	}
	return nil
}
