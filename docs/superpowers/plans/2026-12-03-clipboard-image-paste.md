# Clipboard Image Paste Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让用户在 `superTer` 的 `agy` 格子、`cmd` 格子与 `Ctrl+Shift+I` 多行输入框中直接粘贴 Windows 剪贴板图片，由后端原子落盘并换算路径注入，同时保留纯文本粘贴与零 PowerShell 约束。

**Architecture:** 先通过一次轻量 Windows 实测确认 WebView2 剪贴板读图与 `agy` 路径附件识别格式并回填规格附录；后端新增 `internal/clipimg` 承担魔数校验、20 MB 限额、原子落盘与启动清理，通过 `app.go` 暴露 `SaveClipboardImage`；前端将剪贴板读取/优先级/分块 Base64 编码抽至 `clipboard-paste.ts`，将多行输入框附件草稿模型抽至 `composer-model.ts`，扩展 `send-text.ts` 支持 `agy` 逐张粘贴图片路径后再发正文与回车，并集成到 `main.ts` 与 `composer.ts`。

**Tech Stack:** Go 1.26 + Wails v2.17 + WebView2；TypeScript 5.9 + Vite 7 + Vitest 5 + xterm.js 6。

**Spec:** [docs/superpowers/specs/2026-12-03-clipboard-image-paste-design.md](file:///mnt/d/project/superTer/docs/superpowers/specs/2026-12-03-clipboard-image-paste-design.md)

## Global Constraints

- 零 PowerShell：`bash scripts/check-no-powershell.sh` 退出码必须为 `0`；交叉编译命令 `./scripts/build.sh`（`CGO_ENABLED=0`，`windows/amd64`）必须通过。
- 临时图片目录固定为 `%LOCALAPPDATA%\superTer\clipboard\`，经现有 `paths.WinToWSL` 换算为 `/mnt/<盘符>/.../superTer/clipboard/...`；文件名仅含 ASCII 安全字符 `clip-YYYYMMDD-HHMMSS-mmm-<8hex>.<ext>`。
- 单张图片体积上限 `20 * 1024 * 1024` 字节（20 MB），受支持图片类型按 `image/png` > `image/jpeg` > `image/webp` > `image/gif` > `image/bmp` 优先；多行输入框单格子草稿上限 `10` 张。
- 启动清理阈值：`clip-*` 文件超过 `7 * 24h` 删除，剩余超过 `200` 张按修改时间从旧到新淘汰；`.tmp-*` 残留超过 `1h` 删除。
- 终端格子粘贴图片后等待用户手动回车，保持与拖放文件一致；剪贴板含非空 `text/plain` 时优先粘贴文本。
- 界面沿用 `#1a1a1a` / `#242424` / `#0c0c0c` 深色主题与 `Ctrl+Shift` 快捷键体系。
- 所有 Go 命令前缀：`export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH"`。

## Review Focus

1. **复制 Excel 表格或富文本（剪贴板同时含 `text/plain` 与 `image/png`）**：存在非空 `text/plain` 时优先粘贴纯文本，保留文本工作流（由 Task 4 与 Task 5 测试固定）。
2. **伪装 MIME、非图片载荷与超 20 MB 图片**：标注 `image/png` 但实际为 JPEG 字节流时按魔数保存为 `.jpg`；空数据、非图片文本或超 20 MB 载荷被拒绝且目录无残留 `.tmp-*`；前端在 Base64 编码前拦截超 20 MB 图片并提示（由 Task 2 与 Task 4 测试固定）。
3. **异步落盘与发送中途切换焦点或关闭目标格子**：落盘期间切去其他格子仍贴回原触发格子；原触发格子已关闭时静默丢弃；多行输入框向 `agy` 连续粘贴多张图片中途格子关闭时立即中止后续粘贴与回车（由 Task 4 与 Task 5 测试固定）。
4. **多行输入框仅发图片、发送失败重试与「存为指令」边界**：无文字有附件允许 `Ctrl+Enter` 提交；发送失败保留草稿文字与全部附件且预览 URL 有效；仅含图片点击「存为指令」提示 `仅支持将文字内容存为指令`；移除附件、发送成功或格子关闭时调用 `URL.revokeObjectURL`（由 Task 5 测试固定）。
5. **启动清理遇到混合文件与单文件删除失败**：目录内混有子目录、用户自放的非 `clip-*` 文件、1 小时内的新 `.tmp-*` 与过期/超量 `clip-*` 时，仅删除符合条件的旧文件，单文件删除失败跳过并继续清理其余文件（由 Task 2 测试固定）。

---

### Task 1: 前置小实测（Windows WebView2 读图与 `agy` 路径附件格式验证）

**Files:**
- Modify: `docs/superpowers/specs/2026-12-03-clipboard-image-paste-design.md`（回填附录实测结论）

**Interfaces:**
- Consumes: 现有已构建的 `build/bin/superTer.exe`（具备 `OnFileDrop` 与 `agy` 格子）
- Produces: 确认以下四项运行时常量并记录在规格文档附录，供 Task 4 与 Task 5 直接使用：
  - `AGY_IMAGE_PASTE_SUFFIX`（`''` 或 `' '`）
  - `IMAGE_PASTE_GAP`（`agy` 连续两张图片路径粘贴的稳定间隔毫秒数，默认 `80`）
  - WebView2 `navigator.clipboard.read()` 是否可用（若受限则触发方案二 Go Win32 读取层兜底）
  - `<textarea>` 内 `Ctrl+Shift+V` 是否触发原生 `paste` 事件（若未触发则在 Task 5 的 `composer.ts` `keydown` 中补齐显式读取）

- [ ] **Step 1: 验证 `agy` 接收 `term.paste` 传入 WSL 图片路径的行为**

在 Windows 上启动现有 `superTer.exe` 并打开一个 `agy` 格子，配合用户完成四组观察：
1. 将一张本地 PNG 文件拖入 `agy` 格子（当前代码经 `formatDropped` 发送带末尾空格的 `/mnt/<盘符>/.../xxx.png `），确认 `agy` 是否将其识别为图片附件卡片。
2. 复制不带末尾空格的同一路径 `/mnt/<盘符>/.../xxx.png`，在 `agy` 格子按 `Ctrl+Shift+V`，对比是否同样识别为附件卡片。
3. 连续拖入或粘贴两张图片，观察两张是否都挂为附件。
4. 复制包含图片路径与中文说明的多行文本按 `Ctrl+Shift+V` 贴入，确认图文混排单次粘贴是否触发附件。

- [ ] **Step 2: 验证 WebView2 剪贴板读取与多行输入框粘贴事件**

使用 `Win+Shift+S` 截图、聊天软件截图与浏览器右键「复制图片」，在 `superTer` WebView2 DevTools（或临时验证构建）检查：
1. `await navigator.clipboard.read()` 返回的 `types` 列表（确认 `text/plain` 是否为空以及是否包含 `image/png` 等类型，且无权限弹窗）。
2. 在 `Ctrl+Shift+I` 多行输入框内分别按 `Ctrl+V` 与 `Ctrl+Shift+V`，确认 `paste` 事件的 `clipboardData.items` 是否包含 `image/*` 文件项。

- [ ] **Step 3: 将实测结论回填至规格附录并提交**

更新 `docs/superpowers/specs/2026-12-03-clipboard-image-paste-design.md` 末尾附录的「待测」项为真实观测结论，记录最终采用的 `AGY_IMAGE_PASTE_SUFFIX`、`IMAGE_PASTE_GAP` 与读取层选择。

```bash
git add docs/superpowers/specs/2026-12-03-clipboard-image-paste-design.md
git commit -m "docs: record windows clipboard and agy image paste spike results"
```

---

### Task 2: 后端图片校验、原子落盘与启动清理（`internal/clipimg`）

**Files:**
- Create: `internal/clipimg/clipimg.go`
- Create: `internal/clipimg/clipimg_test.go`

**Interfaces:**
- Consumes: `paths.WinToWSL(win string) (string, error)`（`internal/paths/paths.go` 已有）
- Produces:
  - `clipimg.MaxImageBytes = 20 * 1024 * 1024`
  - `clipimg.DefaultMaxAge = 7 * 24 * time.Hour`
  - `clipimg.DefaultMaxFiles = 200`
  - `clipimg.TempMaxAge = time.Hour`
  - `clipimg.SavedImage`（`WinPath string`, `WSLPath string`, `Size int64`，JSON 字段 `winPath` / `wslPath` / `size`）
  - `clipimg.Save(dir, mimeType, dataBase64 string, now func() time.Time, toWSL func(string) (string, error)) (SavedImage, error)`
  - `clipimg.Cleanup(dir string, now time.Time, maxAge time.Duration, maxFiles int) error`

- [ ] **Step 1: Write failing tests in `internal/clipimg/clipimg_test.go`**

```go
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

	// Verify all five supported image formats succeed.
	cases := []struct {
		raw  []byte
		ext  string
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

	// Empty, invalid base64, non-image payload, oversize payload.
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

	// WinToWSL failure must remove the written file so no orphan remains.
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

	// Subdirectory and user file must never be deleted.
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

	// Missing directory returns nil cleanly.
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
```

- [ ] **Step 2: Run test to verify it fails**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./internal/clipimg -v`
Expected: FAIL with package/symbol undefined (`Save`, `Cleanup`, `MaxImageBytes`).

- [ ] **Step 3: Implement `internal/clipimg/clipimg.go`**

实现要求：
- 定义 `MaxImageBytes = 20 * 1024 * 1024`、`DefaultMaxAge = 7 * 24 * time.Hour`、`DefaultMaxFiles = 200`、`TempMaxAge = time.Hour` 与 `SavedImage`。
- `Save` 先去除 `dataBase64` 首尾空白；按 `base64.StdEncoding.DecodedLen(len(clean))` 前置拦截超 `MaxImageBytes` 字符串；解码后校验 `0 < len(raw) <= MaxImageBytes`。
- 使用 `http.DetectContentType(raw)` 识别实际内容类型并映射到扩展名表（`image/png`→`.png`、`image/jpeg`→`.jpg`、`image/webp`→`.webp`、`image/gif`→`.gif`、`image/bmp`→`.bmp`），未命中则拒绝（不信任传入 `mimeType` 作为唯一依据，保持 `mimeType` 参数供后续日志或扩展）。
- 用 `crypto/rand` 生成 4 字节随机 hex，创建目录，写入同目录 `.tmp-<8hex>` 文件并关闭后 `os.Rename` 原子重命名为 `clip-YYYYMMDD-HHMMSS-mmm-<8hex><ext>`；重命名或 `toWSL` 失败时清理已建文件并返回错误。
- `Cleanup` 委托包内 `cleanupWith(dir, now, maxAge, maxFiles, os.Remove)`：跳过目录，删除超过 `TempMaxAge` 的 `.tmp-*` 文件与超过 `maxAge` 的 `clip-*` 文件，并将剩余 `clip-*` 按 `ModTime` 升序（相同时间按文件名升序）截断至 `maxFiles`；单文件删除失败时忽略继续；目录不存在返回 `nil`。

- [ ] **Step 4: Run tests to verify they pass**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./internal/clipimg -v`
Expected: PASS（全部 3 个测试通过）。

- [ ] **Step 5: Commit**

```bash
git add internal/clipimg/clipimg.go internal/clipimg/clipimg_test.go
git commit -m "feat(clipimg): add clipboard image validation, atomic save, and cleanup"
```

---

### Task 3: Wails 后端绑定与启动异步清理（`app.go` + `app_test.go`）

**Files:**
- Modify: `app.go:1-26`, `app.go:54-79`, `app.go:111-176`, `app.go:755-762`
- Modify: `app_test.go`

**Interfaces:**
- Consumes: `clipimg.Save`, `clipimg.Cleanup`, `clipimg.SavedImage`, `clipimg.DefaultMaxAge`, `clipimg.DefaultMaxFiles`, `paths.DataDir`, `paths.WinToWSL`
- Produces:
  - Wails 绑定 `(*App).SaveClipboardImage(mimeType, dataBase64 string) (clipimg.SavedImage, error)`
  - `App` 内部可注入测试钩子：`clipDir string`, `clipToWSLFn func(string) (string, error)`

- [ ] **Step 1: Write failing tests in `app_test.go`**

在 `app_test.go` 新增 `TestSaveClipboardImageBinding` 与 `TestStartupClipboardCleanupHelper`：
```go
func TestSaveClipboardImageBinding(t *testing.T) {
	app, _ := newReadyApp(t, state.State{}, nil)
	clipDir := filepath.Join(t.TempDir(), "clipboard")
	app.clipDir = clipDir
	app.nowFn = func() time.Time { return time.Date(2026, 12, 3, 20, 30, 0, 0, time.UTC) }
	app.clipToWSLFn = func(p string) (string, error) {
		return "/mnt/c/Users/test/AppData/Local/superTer/clipboard/" + filepath.Base(p), nil
	}

	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0}
	got, err := app.SaveClipboardImage("image/png", base64.StdEncoding.EncodeToString(pngBytes))
	if err != nil {
		t.Fatalf("SaveClipboardImage unexpected error: %v", err)
	}
	if !strings.HasPrefix(got.WinPath, clipDir) || !strings.HasSuffix(got.WinPath, ".png") {
		t.Fatalf("unexpected WinPath: %q", got.WinPath)
	}
	if !strings.HasPrefix(got.WSLPath, "/mnt/c/Users/test/AppData/Local/superTer/clipboard/clip-") {
		t.Fatalf("unexpected WSLPath: %q", got.WSLPath)
	}
	if got.Size != int64(len(pngBytes)) {
		t.Fatalf("Size = %d, want %d", got.Size, len(pngBytes))
	}

	if _, err := app.SaveClipboardImage("image/png", base64.StdEncoding.EncodeToString([]byte("not-img"))); err == nil {
		t.Fatal("expected error for invalid image payload")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test . -run TestSaveClipboardImageBinding -v`
Expected: FAIL with `app.SaveClipboardImage undefined`.

- [ ] **Step 3: Implement `SaveClipboardImage` binding and startup cleanup in `app.go`**

- 在 `App` 结构体新增字段 `clipDir string` 与 `clipToWSLFn func(string) (string, error)`。
- 在 `startup(ctx)` 中初始化 `a.clipDir = filepath.Join(dataDir, "clipboard")`，并启动异步 goroutine：`go func(dir string) { _ = clipimg.Cleanup(dir, a.now(), clipimg.DefaultMaxAge, clipimg.DefaultMaxFiles) }(a.clipDir)`。
- 新增绑定方法 `SaveClipboardImage(mimeType, dataBase64 string) (clipimg.SavedImage, error)`：先 `a.wait()`；确定目录（`a.clipDir` 为空时回落 `filepath.Join(paths.DataDir(), "clipboard")`）与路径换算函数（`a.clipToWSLFn` 为空时用 `paths.WinToWSL`）；委托 `clipimg.Save(...)` 返回结果。

- [ ] **Step 4: Run Go tests to verify they pass**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./...`
Expected: PASS（全仓 Go 测试通过）。

- [ ] **Step 5: Commit**

```bash
git add app.go app_test.go
git commit -m "feat(app): expose SaveClipboardImage binding and startup clipboard cleanup"
```

---

### Task 4: 前端剪贴板读取、图文优先级与终端格子粘贴集成

**Files:**
- Modify: `frontend/src/api.ts:1-63`
- Create: `frontend/src/clipboard-paste.ts`
- Create: `frontend/src/clipboard-paste.test.ts`
- Modify: `frontend/src/main.ts:459-469`

**Interfaces:**
- Consumes:
  - `api.saveClipboardImage(mimeType: string, dataBase64: string): Promise<SavedClipboardImage>`
  - `formatDropped(paths: string[], mode: 'agy' | 'plain'): string`（`frontend/src/drop-paths.ts` 已有）
- Produces:
  - `SavedClipboardImage`（`{ winPath: string; wslPath: string; size: number }`，`frontend/src/api.ts`）
  - `MAX_CLIPBOARD_IMAGE_BYTES = 20 * 1024 * 1024`
  - `SUPPORTED_IMAGE_MIMES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif', 'image/bmp'] as const`
  - `AGY_IMAGE_PASTE_SUFFIX`（按 Task 1 实测结果赋值，默认 `''`）
  - `blobToBase64(blob: Blob): Promise<string>`
  - `formatAgyImagePath(wslPath: string): string`
  - `formatClipboardImageForMode(saved: SavedClipboardImage, mode: Mode): string`
  - `readClipboardContent(clipboard: ClipboardLike): Promise<ClipboardReadResult>`
  - `pasteClipboardToPane(opts: PasteToPaneOptions): Promise<void>`

- [ ] **Step 1: Write failing tests in `frontend/src/clipboard-paste.test.ts`**

覆盖以下场景与 Review Focus 1、2、3：
```ts
import { describe, expect, test, vi } from 'vitest'
import {
  AGY_IMAGE_PASTE_SUFFIX,
  MAX_CLIPBOARD_IMAGE_BYTES,
  blobToBase64,
  formatClipboardImageForMode,
  pasteClipboardToPane,
  readClipboardContent,
} from './clipboard-paste'

function makeItem(map: Record<string, Blob>) {
  return {
    types: Object.keys(map),
    getType: async (t: string) => map[t],
  }
}

describe('readClipboardContent', () => {
  test('prefers non-empty text/plain over image when both exist (Excel/rich copy)', async () => {
    const res = await readClipboardContent({
      read: async () => [
        makeItem({
          'text/plain': new Blob(['A1\tB1'], { type: 'text/plain' }),
          'image/png': new Blob([new Uint8Array([1, 2, 3])], { type: 'image/png' }),
        }),
      ],
      readText: async () => '',
    })
    expect(res).toEqual({ kind: 'text', text: 'A1\tB1' })
  })

  test('picks image by MIME priority when text/plain is absent or empty', async () => {
    const png = new Blob([new Uint8Array([0x89, 0x50])], { type: 'image/png' })
    const jpg = new Blob([new Uint8Array([0xff, 0xd8])], { type: 'image/jpeg' })
    const res = await readClipboardContent({
      read: async () => [
        makeItem({
          'text/plain': new Blob([''], { type: 'text/plain' }),
          'image/jpeg': jpg,
          'image/png': png,
        }),
      ],
      readText: async () => '',
    })
    expect(res.kind).toBe('image')
    if (res.kind === 'image') {
      expect(res.mimeType).toBe('image/png')
      expect(res.blob).toBe(png)
    }
  })

  test('falls back to readText when clipboard.read throws', async () => {
    const res = await readClipboardContent({
      read: async () => { throw new Error('blocked') },
      readText: async () => 'fallback text',
    })
    expect(res).toEqual({ kind: 'text', text: 'fallback text' })
  })

  test('returns empty when clipboard has neither text nor supported image', async () => {
    const res = await readClipboardContent({
      read: async () => [makeItem({ 'text/html': new Blob(['<b>x</b>'], { type: 'text/html' }) })],
      readText: async () => '',
    })
    expect(res).toEqual({ kind: 'empty' })
  })
})

describe('blobToBase64 and formatClipboardImageForMode', () => {
  test('encodes binary blob without stack overflow', async () => {
    const bytes = new Uint8Array([0x89, 0x50, 0x4e, 0x47])
    expect(await blobToBase64(new Blob([bytes]))).toBe('iVBORw==')
  })

  test('formats WSL path for agy and quoted Windows path for plain cmd', () => {
    const saved = {
      winPath: 'C:\\Users\\Alice Smith\\AppData\\Local\\superTer\\clipboard\\clip-1.png',
      wslPath: '/mnt/c/Users/Alice Smith/AppData/Local/superTer/clipboard/clip-1.png',
      size: 100,
    }
    expect(formatClipboardImageForMode(saved, 'agy')).toBe(`'${saved.wslPath}'${AGY_IMAGE_PASTE_SUFFIX}`)
    expect(formatClipboardImageForMode(saved, 'plain')).toBe(`"${saved.winPath}" `)
  })
})

describe('pasteClipboardToPane', () => {
  test('saves image and pastes into original target pane even if focus changes mid-save', async () => {
    const pasteA = vi.fn()
    const pasteB = vi.fn()
    let focusedId = 'pane-a'
    const panes = new Map([
      ['pane-a', { mode: 'agy' as const, term: { paste: pasteA } }],
      ['pane-b', { mode: 'agy' as const, term: { paste: pasteB } }],
    ])
    const save = vi.fn(async () => {
      focusedId = 'pane-b'
      return { winPath: 'C:\\clip\\clip-1.png', wslPath: '/mnt/c/clip/clip-1.png', size: 4 }
    })
    const toast = vi.fn()
    await pasteClipboardToPane({
      targetId: focusedId,
      getPane: (id) => panes.get(id),
      clipboard: {
        read: async () => [makeItem({ 'image/png': new Blob([new Uint8Array([1, 2, 3, 4])]) })],
        readText: async () => '',
      },
      saveClipboardImage: save,
      toast,
    })
    expect(save).toHaveBeenCalledTimes(1)
    expect(pasteA).toHaveBeenCalledWith(`/mnt/c/clip/clip-1.png${AGY_IMAGE_PASTE_SUFFIX}`)
    expect(pasteB).not.toHaveBeenCalled()
    expect(toast).not.toHaveBeenCalled()
  })

  test('drops injection silently when target pane closes before save resolves', async () => {
    const panes = new Map([['pane-a', { mode: 'agy' as const, term: { paste: vi.fn() } }]])
    const save = vi.fn(async () => {
      panes.delete('pane-a')
      return { winPath: 'C:\\clip\\clip-1.png', wslPath: '/mnt/c/clip/clip-1.png', size: 4 }
    })
    const toast = vi.fn()
    await pasteClipboardToPane({
      targetId: 'pane-a',
      getPane: (id) => panes.get(id),
      clipboard: {
        read: async () => [makeItem({ 'image/png': new Blob([new Uint8Array([1, 2, 3, 4])]) })],
        readText: async () => '',
      },
      saveClipboardImage: save,
      toast,
    })
    expect(toast).not.toHaveBeenCalled()
  })

  test('rejects images larger than 20 MB before calling backend', async () => {
    const fakeLarge = { size: MAX_CLIPBOARD_IMAGE_BYTES + 1 } as Blob
    const save = vi.fn()
    const toast = vi.fn()
    await pasteClipboardToPane({
      targetId: 'pane-a',
      getPane: () => ({ mode: 'agy', term: { paste: vi.fn() } }),
      clipboard: {
        read: async () => [makeItem({ 'image/png': fakeLarge })],
        readText: async () => '',
      },
      saveClipboardImage: save,
      toast,
    })
    expect(save).not.toHaveBeenCalled()
    expect(toast).toHaveBeenCalledWith('图片超过 20 MB 上限，未粘贴')
  })
})
```

- [ ] **Step 2: Run test to verify it fails**

Run: `npm --prefix frontend test -- src/clipboard-paste.test.ts`
Expected: FAIL with module `./clipboard-paste` not found.

- [ ] **Step 3: Implement `api.ts` binding, `frontend/src/clipboard-paste.ts`, and wire `main.ts`**

1. 在 `frontend/src/api.ts` 新增类型 `SavedClipboardImage = { winPath: string; wslPath: string; size: number }` 与 `saveClipboardImage: (mimeType: string, dataBase64: string): Promise<SavedClipboardImage> => app().SaveClipboardImage(mimeType, dataBase64)`。
2. 创建 `frontend/src/clipboard-paste.ts`：
   - 导出 `MAX_CLIPBOARD_IMAGE_BYTES`、`SUPPORTED_IMAGE_MIMES`、`AGY_IMAGE_PASTE_SUFFIX`（按 Task 1 结论确定）。
   - `blobToBase64(blob)` 通过 `new Uint8Array(await blob.arrayBuffer())` 以 `8192` 字节分块拼接字符串并调用 `btoa`，避免大数组展开栈溢出。
   - `formatAgyImagePath(wslPath)`：安全 POSIX 路径直接返回，含空格或特殊字符时单引号转义，末尾拼接 `AGY_IMAGE_PASTE_SUFFIX`。
   - `readClipboardContent` 与 `pasteClipboardToPane` 严格实现纯文本优先、MIME 优先级、20 MB 前置拦截、空剪贴板静默、读/存失败 `toast` 提示与 `targetId` 存活复检。
3. 更新 `frontend/src/main.ts` 的 `paste()`（约第 464–467 行）：若 `!focused` 返回；否则调用 `pasteClipboardToPane`，传入当前 `focused`、`getPane`（从 `views` 取 `{ mode: v.info.mode, term: v.term }`）、`navigator.clipboard`、`api.saveClipboardImage` 与 `toast`。

- [ ] **Step 4: Run frontend tests and build to verify**

Run: `npm --prefix frontend test && npm --prefix frontend run build`
Expected: PASS（全部 Vitest 用例与 `tsc && vite build` 通过）。

- [ ] **Step 5: Commit**

```bash
git add frontend/src/api.ts frontend/src/clipboard-paste.ts frontend/src/clipboard-paste.test.ts frontend/src/main.ts
git commit -m "feat(frontend): support clipboard image paste in agy and plain panes"
```

---

### Task 5: 多行输入框图片附件条、草稿管理与提交流程

**Files:**
- Create: `frontend/src/composer-model.ts`
- Create: `frontend/src/composer-model.test.ts`
- Modify: `frontend/src/send-text.ts:1-30`
- Modify: `frontend/src/send-text.test.ts`
- Modify: `frontend/src/composer.ts:1-193`
- Create: `frontend/src/composer.test.ts`
- Modify: `frontend/src/main.ts:50-62`, `frontend/src/main.ts:471-493`
- Modify: `frontend/src/style.css:130-137`

**Interfaces:**
- Consumes:
  - `api.saveClipboardImage`, `SavedClipboardImage`, `Mode`（`frontend/src/api.ts`）
  - `MAX_CLIPBOARD_IMAGE_BYTES`, `SUPPORTED_IMAGE_MIMES`, `blobToBase64`, `formatAgyImagePath`（`frontend/src/clipboard-paste.ts`）
  - `formatDropped`（`frontend/src/drop-paths.ts`）
- Produces:
  - `MAX_COMPOSER_ATTACHMENTS = 10`（`frontend/src/composer-model.ts`）
  - `ComposerAttachment`（`{ id: string; winPath: string; wslPath: string; previewUrl: string; name: string; size: number }`）
  - `ComposerDraft`（`{ text: string; attachments: ComposerAttachment[] }`）
  - `canSubmitDraft(draft: ComposerDraft): boolean`
  - `extractPasteEventImage(data: DataTransferLike | null): { mimeType: string; file: Blob } | null`
  - `formatPlainComposerPayload(text: string, winPaths: string[]): string`
  - `IMAGE_PASTE_GAP`（按 Task 1 实测结果赋值，默认 `80`，`frontend/src/send-text.ts`）
  - `sendPaneComposerMessage(views, writePane, id, mode, text, attachments): Promise<boolean>`（`frontend/src/send-text.ts`）

- [ ] **Step 1: Write failing tests for `composer-model.ts`, `send-text.ts`, and `composer.ts`**

1. 在 `frontend/src/composer-model.test.ts` 测试：
   - `canSubmitDraft`：空文字+空附件为 `false`；仅空格+有附件为 `true`；有文字+无附件为 `true`。
   - `extractPasteEventImage`：存在非空 `text/plain` 时返回 `null`（放行原生文本粘贴）；`text/plain` 为空且含多类型图片时按 `SUPPORTED_IMAGE_MIMES` 优先级返回对应图片；无受支持图片返回 `null`。
   - `formatPlainComposerPayload`：单/多张图片 Windows 路径（含空格加双引号）与正文拼接，无正文时仅输出路径（去除多余尾部空白或与 `formatDropped` 一致）。
2. 在 `frontend/src/send-text.test.ts` 新增测试：
   - `agy` 模式：先逐张 `term.paste(formatAgyImagePath(att.wslPath))`（每张间隔 `IMAGE_PASTE_GAP`），再 `term.paste(text)`（仅正文非空时），等待 `SUBMIT_DELAY` 后 `recordKey(true)` 并 `writePane(id, '\r')`。
   - `agy` 模式仅发图片（无正文）：粘贴全部图片路径后直接等待并回车，不额外调用空字符串 `term.paste('')`。
   - `agy` 模式发送多张图片中途目标格子从 `views` 移除：立即返回 `false`，不继续粘贴下一张图片也不发送 `\r`。
   - `plain` 模式：将格式化后的 Windows 路径与正文合并发送并回车。
3. 在 `frontend/src/composer.test.ts`（参照 `file-open-settings.test.ts` 的轻量 Fake DOM 模式，stub `URL.createObjectURL` / `URL.revokeObjectURL`）测试：
   - 在 `<textarea>` 触发含图片的 `paste` 事件：`e.preventDefault()` 被调用，调用 `api.saveClipboardImage`，渲染缩略图附件条；切走 `hide()` 再 `show(paneId)` 后文字与附件均保留。
   - 触发含非空 `text/plain` 与图片的 `paste` 事件：不调用 `preventDefault()`，不调用 `saveClipboardImage`。
   - 附件达到 `MAX_COMPOSER_ATTACHMENTS`（10 张）后继续粘贴，或单张图片超过 `20 MB`：弹 toast 提示上限，不调用 `saveClipboardImage`。
   - 点击附件 `×` 按钮：移除附件、调用 `URL.revokeObjectURL`、焦点回到 `<textarea>`。
   - 仅含图片附件时按 `Ctrl+Enter`：触发 `send(id, '', attachments)`；发送失败时保留草稿文字与全部附件且不 revoke `previewUrl`；发送成功后 revoke 全部 `previewUrl`、清空草稿并关闭。
   - 仅含图片附件时点击「存为指令」：弹 toast `仅支持将文字内容存为指令`，不调用 `saveSnippets`。
   - `paneClosed(paneId)`：revoke 该格子草稿下全部 `previewUrl` 并清除草稿。
   - 发送中（`sending === true`）忽略新的 `paste` 图片事件与附件删除点击。

- [ ] **Step 2: Run tests to verify they fail**

Run: `npm --prefix frontend test -- src/composer-model.test.ts src/send-text.test.ts src/composer.test.ts`
Expected: FAIL with missing module/exports.

- [ ] **Step 3: Implement `composer-model.ts`, `send-text.ts`, `composer.ts`, `main.ts`, and `style.css`**

1. 创建 `frontend/src/composer-model.ts`：实现上述导出类型与纯函数。
2. 更新 `frontend/src/send-text.ts`：新增 `IMAGE_PASTE_GAP` 与 `sendPaneComposerMessage`，复用 `SUBMIT_DELAY` 与存活检查逻辑，确保每次 `await` 后均重新检查 `views.get(id)`。
3. 更新 `frontend/src/composer.ts`：
   - `drafts` 升级为 `Map<string, ComposerDraft>`；新增 `.composer-attachments` 容器挂载在 `this.input` 与 `bar` 之间。
   - 监听 `this.input` 的 `paste` 事件处理图片粘贴（若 Task 1 实测显示 `<textarea>` 内 `Ctrl+Shift+V` 未触发 `paste` 事件，同时在 `this.input` 的 `keydown` 捕获 `Ctrl+Shift+V` 调用 `readClipboardContent` 补齐）。
   - `opts.send` 签名更新为 `(paneId: string, text: string, attachments: ComposerAttachment[]) => Promise<boolean>`。
   - 实现缩略图条渲染、`×` 移除、`URL.revokeObjectURL` 全路径释放、`this.sending` 并发锁、仅发图片提交与「存为指令」纯文本提示。
4. 更新 `frontend/src/main.ts`：将 `composer` 的 `send` 回调接入 `sendPaneComposerMessage`（根据 `views.get(id)?.info.mode` 分流 `agy` 与 `plain`）。
5. 更新 `frontend/src/style.css`：在 `.composer-bar` 附近添加 `.composer-attachments`、`.composer-chip`、`.composer-thumb`、`.composer-chip-name`、`.composer-chip-remove` 深色样式，无附件时配合 `.hidden` 零占位。

- [ ] **Step 4: Run frontend tests and build to verify**

Run: `npm --prefix frontend test && npm --prefix frontend run build`
Expected: PASS（全部 Vitest 用例与生产构建通过）。

- [ ] **Step 5: Commit**

```bash
git add frontend/src/composer-model.ts frontend/src/composer-model.test.ts frontend/src/send-text.ts frontend/src/send-text.test.ts frontend/src/composer.ts frontend/src/composer.test.ts frontend/src/main.ts frontend/src/style.css
git commit -m "feat(composer): add clipboard image attachments, preview strip, and agy/plain send flow"
```

---

### Task 6: 端到端构建、零 PowerShell 审计与 Windows 验收

**Files:**
- Modify: `README.md`（如有需要，补充剪贴板图片粘贴说明）

**Interfaces:**
- Consumes: Task 2–5 全部产物
- Produces: 可在 Windows 运行的 `build/bin/superTer.exe` 与通过的全部自动化校验

- [ ] **Step 1: 运行全量单元测试与前端构建**

Run:
```bash
npm --prefix frontend test
npm --prefix frontend run build
export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./...
```
Expected: 全部 PASS，无类型错误或测试失败。

- [ ] **Step 2: 交叉编译 Windows 可执行文件并运行零 PowerShell 审计**

Run:
```bash
./scripts/build.sh
bash scripts/check-no-powershell.sh
```
Expected: `build/bin/superTer.exe` 生成成功，`check-no-powershell.sh` 退出码 `0`。

- [ ] **Step 3: Windows 真机验收**

启动 `build/bin/superTer.exe` 逐项验证：
1. `Win+Shift+S` 截图后在 `agy` 格子按 `Ctrl+Shift+V`：`agy` 出现图片附件卡片，未自动回车；补充文字按回车后 `agy` 正确识别图片内容。
2. 截图后在干净 `cmd` 格子按 `Ctrl+Shift+V`：插入带必要引号的 Windows 路径，未自动回车。
3. 复制一段代码或 Excel 单元格后按 `Ctrl+Shift+V`：正常粘贴文字。
4. 在 `Ctrl+Shift+I` 多行输入框内粘贴 2 张截图：出现缩略图条，可删除 1 张，按 `Esc` 重开后草稿仍在，按 `Ctrl+Enter` 成功连同正文发给 `agy`；单独发图（无正文）同样成功。
5. 检查 `%LOCALAPPDATA%\superTer\clipboard\` 文件命名规范，重启一次确认清理逻辑无报错、无 PowerShell 告警弹窗。

- [ ] **Step 4: 按需更新 `README.md` 并提交**

如实机验收通过，在 `README.md`「核心特性」中补充剪贴板图片粘贴能力说明并提交。

```bash
git add README.md
git commit -m "docs: document clipboard image paste support in README"
```
