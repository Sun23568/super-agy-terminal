# File Open Settings Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 superTer 终端点击文件或目录路径时按配置在 VS Code 与 Windows 系统默认程序之间自动分流，并提供内置客户端「打开方式设置」弹窗持久化管理规则。

**Architecture:** 后端把配置模型、默认预置、后缀归一化与安全护栏落在 `internal/state`，把路径路由决策与错误文案落在 `internal/filelink`，`app.go` 负责配置读写绑定、带超时的目录探测与 `ShellExecuteW` 调用；前端把后缀解析/校验/过滤抽成纯函数模块 `file-open-model.ts`，`file-open-settings.ts` 复用现有深色模态框体系与串行即时保存模式，通过 `main.ts` 右键菜单与 `Ctrl+Shift+,` 接入。

**Tech Stack:** Go 1.24 + Wails v2 + Win32 `ShellExecuteW`；TypeScript 5.9 + Vite 7 + Vitest 5 + xterm.js 6。

**Spec:** [docs/superpowers/specs/2026-12-03-file-open-settings-design.md](file:///mnt/d/project/superTer/docs/superpowers/specs/2026-12-03-file-open-settings-design.md)

## Global Constraints

- 零 PowerShell：`bash scripts/check-no-powershell.sh` 退出码必须为 `0`；打开文件全程通过 Go 标准库与 Win32 `ShellExecuteW`，`sys_other.go` 保持非 Windows 空实现。
- `state.json` 向后兼容：保留已有字段，新增 `fileOpen` / `fileOpenSeeded`，缺省时平滑初始化；用户手动清空规则列表后重启保持空列表，仅在点击「恢复默认」时还原预置项。
- 界面沿用现有 `#1a1a1a` / `#242424` 深色主题、`#main` 设为 `inert` 的模态框机制以及 `Ctrl+Shift` 快捷键体系。
- 核心路由决策、后缀归一化与配置校验逻辑均由可单元测试的纯函数承载。
- 所有 Go 测试命令前缀：`export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH"`。

## Review Focus

1. **手工篡改或损坏的 `state.json`**：配置文件被手动写入 `"defaultMode": "system"`、非法 `mode`、或将 `.ps1`/`.exe` 设为 `"system"` 时，运行期仍强制脚本走 VS Code、拦截可执行文件走系统默认程序，且非法 `defaultMode`/`dirMode` 回落为 `"vscode"`（由 Task 1 测试固定）。
2. **大写后缀、中文路径与 WSL UNC 路径**：`D:\docs\2026年 报告.XLSX` 与 `\\wsl.localhost\AgentDeck\home\agentdeck\报告.xlsx` 走系统默认程序时直接传原始 Windows 路径而不做 URL 编码，`D:\BUILD.BAT` 等大写脚本仍触发安全护栏（由 Task 1 与 Task 2 测试固定）。
3. **慢盘或 UNC 路径上 `stat` 超时**：点击文件时若目录探测 `stat` 超过 300ms，立即按普通文件继续分流而不阻塞打开（由 Task 2 测试固定）。
4. **用户清空全部规则后的持久化**：保存空规则列表 `[]` 后重新读取 `GetFileOpenConfig()`，返回非 nil 空数组 `[]` 且保留用户选择，不会重新回填预置后缀（由 Task 2 测试固定）。
5. **Wails 拒绝值为纯字符串与中文分隔符输入**：Wails 后端错误在前端常以纯 `string` 形式 reject，`pane-links.ts` 正确展示字符串文案并在空错误时回退为 `无法打开：<path>`；弹窗输入框支持中文逗号/顿号混合输入且大小写去重（由 Task 3 与 Task 4 测试固定）。

---

### Task 1: 配置模型、安全护栏与路由决策纯逻辑（Go `internal/state` + `internal/filelink`）

**Files:**
- Modify: `internal/state/state.go:10-40`
- Test: `internal/state/state_test.go`
- Create: `internal/filelink/open.go`
- Create: `internal/filelink/open_test.go`

**Interfaces:**
- Consumes: `filelink.VSCodeURL(winPath string, line, col int) string`（`internal/filelink/filelink.go` 已有）
- Produces:
  - `state.FileOpenMode`（`FileOpenVSCode = "vscode"`, `FileOpenSystem = "system"`）
  - `state.FileOpenRule`（`Ext string`, `Mode FileOpenMode`）
  - `state.FileOpenConfig`（`DefaultMode FileOpenMode`, `DirMode FileOpenMode`, `Rules []FileOpenRule`）
  - `State.FileOpen FileOpenConfig`, `State.FileOpenSeeded bool`
  - `state.DefaultFileOpenConfig() FileOpenConfig`
  - `state.NormalizeExt(raw string) (string, bool)`
  - `state.IsScriptProtectedExt(ext string) bool`
  - `state.IsExecutableBlockedExt(ext string) bool`
  - `state.IsProtectedExt(ext string) bool`
  - `state.NormalizeFileOpenConfig(cfg FileOpenConfig) (FileOpenConfig, error)`
  - `state.SanitizeLoadedFileOpenConfig(cfg FileOpenConfig) FileOpenConfig`
  - `filelink.OpenAction`（`OpenActionVSCode`, `OpenActionSystem`, `OpenActionBlocked`）
  - `filelink.OpenDecision`（`Action OpenAction`, `Target string`）
  - `filelink.ErrBlockedExecutable`
  - `filelink.ResolveOpenDecision(winPath string, isDir bool, line, col int, cfg state.FileOpenConfig) OpenDecision`

- [ ] **Step 1: Write failing tests in `internal/state/state_test.go` and `internal/filelink/open_test.go`**

在 `internal/state/state_test.go` 新增测试：
```go
func TestDefaultFileOpenConfigAndNormalize(t *testing.T) {
	def := DefaultFileOpenConfig()
	if def.DefaultMode != FileOpenVSCode || def.DirMode != FileOpenVSCode {
		t.Fatalf("defaults = (%q, %q), want (vscode, vscode)", def.DefaultMode, def.DirMode)
	}
	wantSystem := []string{
		"xls", "xlsx", "xlsm", "xlsb", "doc", "docx", "ppt", "pptx", "wps", "et", "dps",
		"pdf",
		"png", "jpg", "jpeg", "gif", "bmp", "webp", "ico", "tif", "tiff", "heic",
		"mp3", "wav", "flac", "m4a", "mp4", "mkv", "avi", "mov", "webm",
	}
	got := map[string]FileOpenMode{}
	for _, r := range def.Rules {
		got[r.Ext] = r.Mode
	}
	for _, ext := range wantSystem {
		if got[ext] != FileOpenSystem {
			t.Fatalf("default rule %q = %q, want system", ext, got[ext])
		}
	}
	for _, ext := range []string{"csv", "md", "txt", "html", "svg", "xml"} {
		if _, ok := got[ext]; ok {
			t.Fatalf("borderline ext %q should not be pre-seeded as rule", ext)
		}
	}

	// Normalize deduplicates (last wins), strips leading dot, lowercases.
	norm, err := NormalizeFileOpenConfig(FileOpenConfig{
		DefaultMode: FileOpenSystem,
		DirMode:     FileOpenVSCode,
		Rules: []FileOpenRule{
			{Ext: " .CSV ", Mode: FileOpenVSCode},
			{Ext: "csv", Mode: FileOpenSystem},
			{Ext: ".MD", Mode: FileOpenVSCode},
		},
	})
	if err != nil {
		t.Fatalf("NormalizeFileOpenConfig error: %v", err)
	}
	wantRules := []FileOpenRule{
		{Ext: "csv", Mode: FileOpenSystem},
		{Ext: "md", Mode: FileOpenVSCode},
	}
	if !reflect.DeepEqual(norm.Rules, wantRules) {
		t.Fatalf("Rules = %#v, want %#v", norm.Rules, wantRules)
	}

	// Empty rules slice normalizes to non-nil empty slice.
	emptyCfg, err := NormalizeFileOpenConfig(FileOpenConfig{DefaultMode: FileOpenVSCode, DirMode: FileOpenVSCode})
	if err != nil || emptyCfg.Rules == nil || len(emptyCfg.Rules) != 0 {
		t.Fatalf("empty rules = (%#v, %v), want non-nil empty slice", emptyCfg.Rules, err)
	}

	// Rejects invalid ext, invalid mode, and protected ext set to system.
	for _, bad := range []FileOpenConfig{
		{DefaultMode: "invalid", DirMode: FileOpenVSCode},
		{DefaultMode: FileOpenVSCode, DirMode: "invalid"},
		{DefaultMode: FileOpenVSCode, DirMode: FileOpenVSCode, Rules: []FileOpenRule{{Ext: "a/b", Mode: FileOpenSystem}}},
		{DefaultMode: FileOpenVSCode, DirMode: FileOpenVSCode, Rules: []FileOpenRule{{Ext: "ps1", Mode: FileOpenSystem}}},
		{DefaultMode: FileOpenVSCode, DirMode: FileOpenVSCode, Rules: []FileOpenRule{{Ext: ".EXE", Mode: FileOpenSystem}}},
		{DefaultMode: FileOpenVSCode, DirMode: FileOpenVSCode, Rules: []FileOpenRule{{Ext: "xlsx", Mode: "other"}}},
	} {
		if _, err := NormalizeFileOpenConfig(bad); err == nil {
			t.Fatalf("expected error for %#v", bad)
		}
	}

	// Protected ext with vscode mode is allowed.
	if _, err := NormalizeFileOpenConfig(FileOpenConfig{
		DefaultMode: FileOpenVSCode,
		DirMode:     FileOpenVSCode,
		Rules:       []FileOpenRule{{Ext: "ps1", Mode: FileOpenVSCode}},
	}); err != nil {
		t.Fatalf("protected ext with vscode mode should succeed: %v", err)
	}
}

func TestSanitizeLoadedFileOpenConfig(t *testing.T) {
	got := SanitizeLoadedFileOpenConfig(FileOpenConfig{
		DefaultMode: "corrupt",
		DirMode:     "",
		Rules: []FileOpenRule{
			{Ext: ".XLSX", Mode: FileOpenSystem},
			{Ext: "bad ext", Mode: FileOpenSystem},
			{Ext: "ps1", Mode: FileOpenSystem},
			{Ext: "exe", Mode: FileOpenSystem},
			{Ext: "md", Mode: "unknown"},
		},
	})
	if got.DefaultMode != FileOpenVSCode || got.DirMode != FileOpenVSCode {
		t.Fatalf("sanitized modes = (%q, %q), want (vscode, vscode)", got.DefaultMode, got.DirMode)
	}
	want := []FileOpenRule{{Ext: "xlsx", Mode: FileOpenSystem}}
	if !reflect.DeepEqual(got.Rules, want) {
		t.Fatalf("sanitized rules = %#v, want %#v", got.Rules, want)
	}
}
```

创建 `internal/filelink/open_test.go`：
```go
package filelink

import (
	"testing"

	"superter/internal/state"
)

func TestResolveOpenDecision(t *testing.T) {
	def := state.DefaultFileOpenConfig()
	allSystem := state.FileOpenConfig{
		DefaultMode: state.FileOpenSystem,
		DirMode:     state.FileOpenSystem,
		Rules: []state.FileOpenRule{
			{Ext: "ps1", Mode: state.FileOpenSystem},
			{Ext: "exe", Mode: state.FileOpenSystem},
		},
	}

	cases := []struct {
		name    string
		winPath string
		isDir   bool
		line    int
		col     int
		cfg     state.FileOpenConfig
		want    OpenDecision
	}{
		{
			name:    "xlsx opens with system default raw path",
			winPath: `D:\docs\2026年 报告.XLSX`,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionSystem, Target: `D:\docs\2026年 报告.XLSX`},
		},
		{
			name:    "wsl unc xlsx opens raw without URL encoding",
			winPath: `\\wsl.localhost\AgentDeck\home\agentdeck\报告.xlsx`,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionSystem, Target: `\\wsl.localhost\AgentDeck\home\agentdeck\报告.xlsx`},
		},
		{
			name:    "csv stays in vscode by default",
			winPath: `D:\docs\data.csv`,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/docs/data.csv"},
		},
		{
			name:    "line number always forces vscode even for xlsx",
			winPath: `D:\docs\report.xlsx`,
			line:    12,
			col:     3,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/docs/report.xlsx:12:3"},
		},
		{
			name:    "directory respects dirMode vscode",
			winPath: `D:\proj`,
			isDir:   true,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/proj"},
		},
		{
			name:    "directory respects dirMode system",
			winPath: `D:\proj`,
			isDir:   true,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionSystem, Target: `D:\proj`},
		},
		{
			name:    "script uppercase bat forced to vscode even when defaultMode is system",
			winPath: `D:\BUILD.BAT`,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/BUILD.BAT"},
		},
		{
			name:    "hand-edited ps1 system rule still forced to vscode",
			winPath: `D:\run.ps1`,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/run.ps1"},
		},
		{
			name:    "exe blocked when resolved mode is system",
			winPath: `D:\Setup.EXE`,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionBlocked, Target: `D:\Setup.EXE`},
		},
		{
			name:    "exe allowed in vscode when defaultMode is vscode",
			winPath: `D:\Setup.EXE`,
			cfg:     def,
			want:    OpenDecision{Action: OpenActionVSCode, Target: "vscode://file/D:/Setup.EXE"},
		},
		{
			name:    "extensionless file uses defaultMode",
			winPath: `D:\proj\Makefile`,
			cfg:     allSystem,
			want:    OpenDecision{Action: OpenActionSystem, Target: `D:\proj\Makefile`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveOpenDecision(tc.winPath, tc.isDir, tc.line, tc.col, tc.cfg)
			if got != tc.want {
				t.Fatalf("ResolveOpenDecision = %#v, want %#v", got, tc.want)
			}
		})
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./internal/state ./internal/filelink`
Expected: FAIL（新增类型与函数尚未定义）。

- [ ] **Step 3: Implement config model in `internal/state/state.go` and routing in `internal/filelink/open.go`**

- 在 `internal/state/state.go` 中实现：
  - `FileOpenMode`（`FileOpenVSCode = "vscode"`, `FileOpenSystem = "system"`）、`FileOpenRule`、`FileOpenConfig`，以及 `State` 字段 `FileOpen` / `FileOpenSeeded`。
  - `DefaultFileOpenConfig()`：返回 `DefaultMode: FileOpenVSCode`, `DirMode: FileOpenVSCode` 与规格 §5.2 列出的全部 31 个预置 `system` 规则的新切片副本。
  - `NormalizeExt(raw string) (string, bool)`：去首尾空白，仅剥离一个前导 `.`，转小写，校验长度 1–16 且全为 ASCII 字母或数字。
  - 脚本护栏集合：`bat`, `cmd`, `ps1`, `psm1`, `psd1`, `vbs`, `vbe`, `js`, `jse`, `wsf`, `wsh`, `hta`, `reg`, `sh`。
  - 可执行护栏集合：`exe`, `msi`, `msp`, `com`, `scr`, `pif`, `cpl`, `msc`, `lnk`, `url`, `inf`, `jar`。
  - `NormalizeFileOpenConfig(cfg FileOpenConfig) (FileOpenConfig, error)`：校验 `DefaultMode`/`DirMode` 与每条规则的 `Ext`/`Mode`；受保护后缀配 `system` 时返回明确中文错误（如 `后缀 .ps1 受安全保护，无法设为系统默认程序`）；按顺序去重（后项覆盖前项位置或保序更新）；保证返回 `Rules != nil`。
  - `SanitizeLoadedFileOpenConfig(cfg FileOpenConfig) FileOpenConfig`：非法 `DefaultMode`/`DirMode` 回落 `FileOpenVSCode`，忽略非法或受保护-`system` 规则，保证返回 `Rules != nil`。
- 在 `internal/filelink/open.go` 中实现 `OpenAction`、`OpenDecision`、`ErrBlockedExecutable` 与 `ResolveOpenDecision(winPath string, isDir bool, line, col int, cfg state.FileOpenConfig) OpenDecision`，严格按规格 §5.1 优先级执行（目录 → 脚本护栏 → 可执行护栏/行号 → 普通后缀规则 → `DefaultMode`）。提取后缀时先取最后一个 `\` 或 `/` 之后的文件名再取最后一个 `.` 后的部分（不依赖宿主 OS 的 `filepath.Ext` 分隔符），保证在 Linux 单测环境下也能正确解析 `D:\docs\报告.XLSX`。

- [ ] **Step 4: Run tests to verify they pass**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test -v ./internal/state ./internal/filelink`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/state/state.go internal/state/state_test.go internal/filelink/open.go internal/filelink/open_test.go
git commit -m "feat(filelink): add file open config model, safety guardrails, and routing logic"
```

---

### Task 2: 后端 Wails 绑定、目录探测与错误语义（Go `app.go`, `sys_windows.go`）

**Files:**
- Modify: `sys_windows.go:85-111`
- Modify: `app.go:374-410, 638-696`
- Test: `app_test.go`

**Interfaces:**
- Consumes: Task 1 的 `state.FileOpenConfig`、`state.DefaultFileOpenConfig`、`state.NormalizeFileOpenConfig`、`state.SanitizeLoadedFileOpenConfig`、`filelink.ResolveOpenDecision`、`filelink.OpenAction*`、`filelink.ErrBlockedExecutable`
- Produces (Wails bindings on `*App`):
  - `GetFileOpenConfig() state.FileOpenConfig`
  - `SaveFileOpenConfig(cfg state.FileOpenConfig) (state.FileOpenConfig, error)`
  - `ResetFileOpenConfig() (state.FileOpenConfig, error)`
  - `OpenInEditor(winPath string, line, col int) error`（保持原方法名；返回面向用户的中文错误文案且 `Unwrap()` 保留底层错误）

- [ ] **Step 1: Write failing tests in `app_test.go`**

在 `app_test.go` 新增以下测试并更新 `TestOpenInEditorBuildsVSCodeURLAndPropagatesError`：
```go
func TestFileOpenConfigSeedSaveEmptyAndReset(t *testing.T) {
	app, statePath := newReadyApp(t, state.State{}, nil)

	// First call seeds defaults and persists FileOpenSeeded.
	got := app.GetFileOpenConfig()
	if got.DefaultMode != state.FileOpenVSCode || got.DirMode != state.FileOpenVSCode || len(got.Rules) == 0 {
		t.Fatalf("seeded config = %#v, want defaults", got)
	}
	saved := state.Load(statePath)
	if !saved.FileOpenSeeded {
		t.Fatal("expected FileOpenSeeded=true after GetFileOpenConfig")
	}

	// Saving empty rules persists and does NOT re-seed on subsequent GetFileOpenConfig.
	emptyRes, err := app.SaveFileOpenConfig(state.FileOpenConfig{
		DefaultMode: state.FileOpenVSCode,
		DirMode:     state.FileOpenSystem,
		Rules:       []state.FileOpenRule{},
	})
	if err != nil {
		t.Fatalf("SaveFileOpenConfig(empty) error: %v", err)
	}
	if emptyRes.Rules == nil || len(emptyRes.Rules) != 0 || emptyRes.DirMode != state.FileOpenSystem {
		t.Fatalf("emptyRes = %#v", emptyRes)
	}
	reloaded := state.Load(statePath)
	app2, _ := newReadyApp(t, reloaded, nil)
	got2 := app2.GetFileOpenConfig()
	if got2.Rules == nil || len(got2.Rules) != 0 || got2.DirMode != state.FileOpenSystem {
		t.Fatalf("reloaded empty config = %#v, want empty rules preserved", got2)
	}

	// Rejecting protected ext as system does not overwrite persisted state.
	if _, err := app.SaveFileOpenConfig(state.FileOpenConfig{
		DefaultMode: state.FileOpenVSCode,
		DirMode:     state.FileOpenVSCode,
		Rules:       []state.FileOpenRule{{Ext: "ps1", Mode: state.FileOpenSystem}},
	}); err == nil {
		t.Fatal("expected SaveFileOpenConfig to reject ps1=system")
	}

	// Reset restores defaults.
	resetCfg, err := app.ResetFileOpenConfig()
	if err != nil {
		t.Fatalf("ResetFileOpenConfig error: %v", err)
	}
	if resetCfg.DirMode != state.FileOpenVSCode || len(resetCfg.Rules) == 0 {
		t.Fatalf("resetCfg = %#v, want defaults", resetCfg)
	}
}

func TestOpenInEditorRoutingErrorsAndStatTimeout(t *testing.T) {
	tmp := t.TempDir()
	dirWin, _ := filelink.ToWindows(tmp, ".")

	app, _ := newReadyApp(t, state.State{}, nil)
	var opened []string
	app.openURLFn = func(u string) error {
		opened = append(opened, u)
		return nil
	}

	// Default config: xlsx -> system raw path; go -> vscode URL; dir -> vscode URL.
	if err := app.OpenInEditor(`D:\docs\报告.xlsx`, 0, 0); err != nil {
		t.Fatalf("open xlsx error: %v", err)
	}
	if err := app.OpenInEditor(dirWin, 0, 0); err != nil {
		t.Fatalf("open dir error: %v", err)
	}
	wantDirURL := filelink.VSCodeURL(dirWin, 0, 0)
	if !reflect.DeepEqual(opened, []string{`D:\docs\报告.xlsx`, wantDirURL}) {
		t.Fatalf("opened = %#v", opened)
	}

	// Switch dirMode=system and defaultMode=system -> dir opens raw path, exe blocked, no-assoc formatted.
	_, err := app.SaveFileOpenConfig(state.FileOpenConfig{
		DefaultMode: state.FileOpenSystem,
		DirMode:     state.FileOpenSystem,
		Rules:       []state.FileOpenRule{},
	})
	if err != nil {
		t.Fatal(err)
	}
	opened = nil
	if err := app.OpenInEditor(dirWin, 0, 0); err != nil {
		t.Fatalf("open dir system error: %v", err)
	}
	if !reflect.DeepEqual(opened, []string{dirWin}) {
		t.Fatalf("dir system opened = %#v, want [%q]", opened, dirWin)
	}

	// Executable blocked when resolved to system.
	opened = nil
	err = app.OpenInEditor(`D:\tool\installer.exe`, 0, 0)
	if !errors.Is(err, filelink.ErrBlockedExecutable) {
		t.Fatalf("exe err = %v, want ErrBlockedExecutable", err)
	}
	if err.Error() != `为防止误运行，已拦截用系统默认程序打开：D:\tool\installer.exe` {
		t.Fatalf("exe err msg = %q", err.Error())
	}
	if len(opened) != 0 {
		t.Fatalf("blocked exe should not invoke openURL, got %#v", opened)
	}

	// SE_ERR_NOASSOC error message for system mode.
	app.openURLFn = func(string) error { return fmt.Errorf("ShellExecuteW failed: %w", errNoAssociation) }
	err = app.OpenInEditor(`D:\docs\a.xlsx`, 0, 0)
	if err == nil || err.Error() != `无法用系统默认程序打开（未关联默认应用）：D:\docs\a.xlsx` {
		t.Fatalf("no-assoc err = %v", err)
	}

	// Stat timeout falls back to file routing without hanging.
	app.statTimeout = 25 * time.Millisecond
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	app.statFn = func(string) (os.FileInfo, error) {
		<-block
		return nil, nil
	}
	var lastTarget string
	app.openURLFn = func(u string) error {
		lastTarget = u
		return nil
	}
	start := time.Now()
	if err := app.OpenInEditor(`D:\slow\a.xlsx`, 0, 0); err != nil {
		t.Fatalf("open on stat timeout error: %v", err)
	}
	if time.Since(start) > 300*time.Millisecond {
		t.Fatalf("OpenInEditor hung on slow stat")
	}
	if lastTarget != `D:\slow\a.xlsx` {
		t.Fatalf("lastTarget = %q, want raw xlsx path", lastTarget)
	}
}
```
保留并确认原 `TestOpenInEditorBuildsVSCodeURLAndPropagatesError` 仍断言 `errors.Is(err, wantErr)` 且新增断言错误消息为 `无法用 VS Code 打开：D:\x`。

- [ ] **Step 2: Run tests to verify they fail**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test -run 'TestFileOpenConfig|TestOpenInEditor' .`
Expected: FAIL（方法与错误类型尚未定义）。

- [ ] **Step 3: Implement backend bindings, `errNoAssociation`, and `OpenInEditor` routing**

- 在 `app.go` 定义 `var errNoAssociation = errors.New("no file association")` 与 `type openPathError struct { msg string; cause error }`（实现 `Error() string` 返回 `msg` 和 `Unwrap() error` 返回 `cause`）。
- 在 `sys_windows.go` 的 `openURL` 中，当 `r1 == 31`（`SE_ERR_NOASSOC`）时返回 `fmt.Errorf("ShellExecuteW failed (code %d): %w", r1, errNoAssociation)`。
- 在 `app.go` 新增：
  - `GetFileOpenConfig() state.FileOpenConfig`（首次且 `!a.st.FileOpenSeeded` 时初始化 `state.DefaultFileOpenConfig()` 并置 `FileOpenSeeded = true`，落盘 `a.statePath`；返回深拷贝且 `Rules` 非 nil）。
  - `SaveFileOpenConfig(cfg state.FileOpenConfig) (state.FileOpenConfig, error)`（调用 `state.NormalizeFileOpenConfig`，通过后更新 `a.st.FileOpen`、`a.st.FileOpenSeeded = true` 并落盘）。
  - `ResetFileOpenConfig() (state.FileOpenConfig, error)`（重置为 `state.DefaultFileOpenConfig()`，置 `FileOpenSeeded = true` 并落盘）。
  - `statIsDirWithTimeout(winPath string) bool`（复用 `a.statFn` / `statWinPath` 与 `a.statTimeout` / `pathStatTimeout`，超时或错误返回 `false`）。
  - 更新 `OpenInEditor(winPath string, line, col int) error`：获取当前配置与 `isDir`，调用 `filelink.ResolveOpenDecision`，处理 `OpenActionBlocked`、`OpenActionVSCode`、`OpenActionSystem` 并返回对应的 `openPathError`（`无法用 VS Code 打开：<winPath>`、`无法用系统默认程序打开：<winPath>`、`无法用系统默认程序打开（未关联默认应用）：<winPath>`、`为防止误运行，已拦截用系统默认程序打开：<winPath>`）。

- [ ] **Step 4: Run Go tests and Windows cross-compile check**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./... && GOOS=windows GOARCH=amd64 go test -c -o /dev/null .`
Expected: 全部 PASS，Windows 交叉编译无报错。

- [ ] **Step 5: Commit**

```bash
git add app.go app_test.go sys_windows.go
git commit -m "feat(app): add file open config bindings and ShellExecuteW routing"
```

---

### Task 3: 前端 API、快捷键与链接错误提示透传（TS `api.ts`, `keys.ts`, `pane-links.ts`）

**Files:**
- Modify: `frontend/src/api.ts:13-47`
- Modify: `frontend/src/keys.ts:1-54`
- Test: `frontend/src/keys.test.ts`
- Modify: `frontend/src/pane-links.ts:158-167`
- Test: `frontend/src/pane-links.test.ts`

**Interfaces:**
- Consumes: Task 2 的 `App.GetFileOpenConfig`、`App.SaveFileOpenConfig`、`App.ResetFileOpenConfig`、`App.OpenInEditor`
- Produces:
  - `api.ts`: `FileOpenMode`, `FileOpenRule`, `FileOpenConfig`, `api.getFileOpenConfig()`, `api.saveFileOpenConfig(cfg)`, `api.resetFileOpenConfig()`
  - `keys.ts`: `Action` 增加 `'openSettings'`（`Ctrl+Shift+Comma`），`isModalAllowedAction('openSettings') === false`

- [ ] **Step 1: Write failing tests in `frontend/src/keys.test.ts` and `frontend/src/pane-links.test.ts`**

在 `frontend/src/keys.test.ts`：
- 将 `'openSettings'` 加入 `isModalAllowedAction` 返回 `false` 的用例列表。
- 在 `actionFor new shortcuts` 中增加 `['Comma', 'openSettings']`。

在 `frontend/src/pane-links.test.ts`：
- 更新 `toasts exact error message when openInEditor rejects`：验证后端抛 `new Error('无法用系统默认程序打开：D:\\proj\\a.xlsx')`、抛纯字符串 `'为防止误运行，已拦截用系统默认程序打开：D:\\proj\\a.exe'` 以及抛空字符串 `''`（回退为 `'无法打开：D:\\proj\\src\\main.ts'`）时的 toast 精确文案。
- 同步更新 OSC 8 失败断言（`throw new Error('无法用 VS Code 打开：D:\\a.md')` 透传原文）。

- [ ] **Step 2: Run Vitest to verify they fail**

Run: `cd frontend && npm test -- src/keys.test.ts src/pane-links.test.ts`
Expected: FAIL（`openSettings` 未映射且 `pane-links.ts` 仍硬编码错误文案）。

- [ ] **Step 3: Implement changes in `api.ts`, `keys.ts`, and `pane-links.ts`**

- `frontend/src/api.ts`：导出 `FileOpenMode`、`FileOpenRule`、`FileOpenConfig`，在 `api` 对象增加 `getFileOpenConfig`、`saveFileOpenConfig`、`resetFileOpenConfig`。
- `frontend/src/keys.ts`：`Action` 联合类型增加 `'openSettings'`，`actionFor` 增加 `case 'Comma': return 'openSettings'`。
- `frontend/src/pane-links.ts`：`openResolved` 的 `catch (err)` 提取错误文本（`err instanceof Error ? err.message : typeof err === 'string' ? err : ''`），`trim()` 后非空则原样传给 `deps.onToast`，为空时回退 `'无法打开：' + resolved`。

- [ ] **Step 4: Run Vitest to verify they pass**

Run: `cd frontend && npm test -- src/keys.test.ts src/pane-links.test.ts`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add frontend/src/api.ts frontend/src/keys.ts frontend/src/keys.test.ts frontend/src/pane-links.ts frontend/src/pane-links.test.ts
git commit -m "feat(frontend): add file open config API, Ctrl+Shift+, shortcut, and toast passthrough"
```

---

### Task 4: 打开方式设置纯逻辑模块（TS `file-open-model.ts`）

**Files:**
- Create: `frontend/src/file-open-model.ts`
- Create: `frontend/src/file-open-model.test.ts`

**Interfaces:**
- Consumes: `FileOpenMode`, `FileOpenRule`（from `./api`）
- Produces:
  - `SCRIPT_PROTECTED_EXTS: ReadonlySet<string>`
  - `EXECUTABLE_BLOCKED_EXTS: ReadonlySet<string>`
  - `isProtectedExt(ext: string): boolean`
  - `parseExtInput(raw: string): { exts: string[]; invalid: string[] }`
  - `addRules(rules: FileOpenRule[], rawInput: string, mode: FileOpenMode): { rules: FileOpenRule[]; error: string | null }`
  - `setRuleMode(rules: FileOpenRule[], ext: string, mode: FileOpenMode): { rules: FileOpenRule[]; error: string | null }`
  - `removeRule(rules: FileOpenRule[], ext: string): FileOpenRule[]`
  - `filterRules(rules: FileOpenRule[], query: string): FileOpenRule[]`

- [ ] **Step 1: Write failing unit tests in `frontend/src/file-open-model.test.ts`**

覆盖以下断言：
```ts
import { describe, expect, test } from 'vitest'
import { addRules, filterRules, isProtectedExt, parseExtInput, removeRule, setRuleMode } from './file-open-model'

describe('parseExtInput', () => {
  test('splits spaces, English/Chinese commas, Chinese ideographic comma, semicolons and deduplicates', () => {
    expect(parseExtInput(' .CSV, md，.PDF、tsv; csv ')).toEqual({
      exts: ['csv', 'md', 'pdf', 'tsv'],
      invalid: [],
    })
  })

  test('collects invalid tokens without dropping valid ones', () => {
    expect(parseExtInput('csv ..bad a/b 12345678901234567')).toEqual({
      exts: ['csv'],
      invalid: ['..bad', 'a/b', '12345678901234567'],
    })
  })
})

describe('addRules / setRuleMode / removeRule / filterRules', () => {
  test('adds new extensions and updates existing extension mode in place', () => {
    const base = [{ ext: 'xlsx', mode: 'system' as const }]
    const res = addRules(base, '.xlsx, csv', 'vscode')
    expect(res.error).toBeNull()
    expect(res.rules).toEqual([
      { ext: 'xlsx', mode: 'vscode' },
      { ext: 'csv', mode: 'vscode' },
    ])
  })

  test('rejects empty input, invalid ext, and protected ext set to system', () => {
    expect(addRules([], '   ', 'system').error).toBeTruthy()
    expect(addRules([], 'a/b', 'system').error).toContain('a/b')
    expect(addRules([], '.ps1', 'system').error).toContain('.ps1')
    expect(addRules([], 'exe', 'system').error).toContain('.exe')
    expect(isProtectedExt('BAT')).toBe(true)
    expect(isProtectedExt('xlsx')).toBe(false)
  })

  test('allows protected ext set to vscode, blocks switching it to system', () => {
    const added = addRules([], 'ps1', 'vscode')
    expect(added.error).toBeNull()
    expect(setRuleMode(added.rules, 'ps1', 'system').error).toContain('.ps1')
    expect(setRuleMode([{ ext: 'xlsx', mode: 'system' }], 'xlsx', 'vscode')).toEqual({
      rules: [{ ext: 'xlsx', mode: 'vscode' }],
      error: null,
    })
  })

  test('removes rule and filters ignoring leading dot and case', () => {
    const list = [
      { ext: 'xlsx', mode: 'system' as const },
      { ext: 'csv', mode: 'vscode' as const },
    ]
    expect(removeRule(list, 'xlsx')).toEqual([{ ext: 'csv', mode: 'vscode' }])
    expect(filterRules(list, '.XL')).toEqual([{ ext: 'xlsx', mode: 'system' }])
    expect(filterRules(list, '')).toEqual(list)
  })
})
```

- [ ] **Step 2: Run Vitest to verify it fails**

Run: `cd frontend && npm test -- src/file-open-model.test.ts`
Expected: FAIL（`file-open-model.ts` 不存在）。

- [ ] **Step 3: Implement `frontend/src/file-open-model.ts`**

实现与后端 Task 1 完全一致的护栏后缀集合（脚本 14 项、可执行 12 项）、分隔符拆分与校验正则 `/^[a-z0-9]{1,16}$/`，以及纯函数 `parseExtInput`、`addRules`、`setRuleMode`、`removeRule`、`filterRules`。所有修改函数返回新数组，不原地修改入参。

- [ ] **Step 4: Run Vitest to verify it passes**

Run: `cd frontend && npm test -- src/file-open-model.test.ts`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add frontend/src/file-open-model.ts frontend/src/file-open-model.test.ts
git commit -m "feat(frontend): add pure model for file open settings validation and rule editing"
```

---

### Task 5: 客户端「打开方式设置」弹窗、样式与主界面接线（TS `file-open-settings.ts`, `main.ts`, `style.css`）

**Files:**
- Create: `frontend/src/file-open-settings.ts`
- Modify: `frontend/src/main.ts:1-65, 315-430, 480-575`
- Modify: `frontend/src/style.css:120-137`

**Interfaces:**
- Consumes:
  - Task 3 的 `api.getFileOpenConfig`、`api.saveFileOpenConfig`、`api.resetFileOpenConfig`、`FileOpenConfig`、`FileOpenMode`
  - Task 4 的 `addRules`、`setRuleMode`、`removeRule`、`filterRules`
  - `trapTab`（from `./snippet-palette`）
- Produces:
  - `FileOpenSettings` 类（`el: HTMLElement`, `open: boolean`, `show()`, `hide()`, `toggle()`）

- [ ] **Step 1: Implement `frontend/src/file-open-settings.ts`**

参照 `SnippetPalette` 的模态框结构与防竞态模式实现 `FileOpenSettings(onOpen: () => void, onClose: () => void)`：
- 容器复用 `.dir-picker-backdrop hidden` + `.dir-picker.file-open-settings`，`role="dialog"`、`aria-modal="true"`、`aria-label="打开方式设置"`；点击遮罩或右上角 `×` 调用 `hide()`；`Tab`/`Shift+Tab` 调用 `trapTab(this.dialog, e.shiftKey)`。
- 顶部基础设置区：
  - 「默认打开方式」分段切换按钮（`VS Code` / `系统默认程序`）+ 说明文案「未命中下方后缀规则的普通文件使用此方式，带行号路径固定走 VS Code」。
  - 「文件夹打开方式」分段切换按钮（`VS Code` / `资源管理器`）。
- 后缀规则区：
  - 新增行：输入框（placeholder `输入后缀，如 csv、md（支持多个，用逗号或空格分隔）`）+ 打开方式切换（`系统默认程序` / `VS Code`，默认选 `系统默认程序`）+ 「添加」按钮（输入框按 `Enter` 触发，尊重 `e.isComposing`）。
  - 筛选框：输入框（placeholder `筛选已配置后缀…`），实时调用 `filterRules`。
  - 规则列表：展示筛选后的每条 `.ext`，右侧提供 `系统默认程序` / `VS Code` 分段切换与「删除」按钮；全部规则为空时显示提示「暂无后缀规则，所有普通文件将按上方默认打开方式打开」；筛选无命中时显示「未找到匹配的后缀」。
  - 行内错误条（`.dir-picker-error`）：展示校验错误或后端保存失败文案。
- 底部操作栏：
  - 左侧安全提示「脚本固定用 VS Code，可执行文件禁止用系统默认程序运行」。
  - 右侧「恢复默认」按钮（调用 `api.resetFileOpenConfig()`）。
- 异步状态控制：
  - `show()` 递增 `reqSeq`，先设 `loaded = false` 并禁用编辑控件，异步调用 `api.getFileOpenConfig()`；仅当 `seq === this.reqSeq && this.open` 时回填状态并解锁控件。
  - 所有写操作串行排入 `saveChain`，先乐观更新 UI，失败时回滚到上一次已持久化快照并展示行内错误。

- [ ] **Step 2: Wire `FileOpenSettings` into `frontend/src/main.ts` and add styles in `frontend/src/style.css`**

在 `frontend/src/main.ts`：
- 实例化 `fileOpenSettings = new FileOpenSettings(() => { main.inert = true }, () => { main.inert = false; focusPane(focused) })` 并挂载到 `document.body`。
- `anyModalOpen()` 包含 `fileOpenSettings.open`。
- `showMenu` 在「恢复默认字号」下方增加 `item('打开方式设置', 'Ctrl+Shift+,', () => openFileOpenSettings())`（同步适当调高菜单保底高度估算，避免靠底右键裁切）。
- 新增 `openFileOpenSettings()`：关闭 `history` 抽屉后调用 `fileOpenSettings.show()`。
- `onAction(a)`：
  - 在 `composer.open` 判断之后增加 `if (fileOpenSettings.open) { if (a === 'openSettings') fileOpenSettings.hide(); return }`。
  - `switch (a)` 增加 `case 'openSettings': return openFileOpenSettings()`。
- 全局 `keydown` 捕获处理器：将 `fileOpenSettings.open ? fileOpenSettings.el` 加入 `modal` 判定，并在 `Escape`（非 `isComposing`）分支中调用 `fileOpenSettings.hide()`。

在 `frontend/src/style.css` 末尾追加 `.file-open-*` 样式（复用 `.dir-picker-*` 配色与圆角，固定合理宽高 `width: 580px; max-height: 78vh;` 与规则区滚动高度）。

- [ ] **Step 3: Run full verification suite**

Run:
1. `cd frontend && npm test && npm run build`
   Expected: 所有 Vitest 用例通过，`tsc && vite build` 零错误。
2. `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./...`
   Expected: 所有 Go 包测试 PASS。
3. `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && GOOS=windows GOARCH=amd64 go test -c -o /dev/null .`
   Expected: 退出码 0。
4. `bash scripts/check-no-powershell.sh`
   Expected: 退出码 0。

- [ ] **Step 4: Commit**

```bash
git add frontend/src/file-open-settings.ts frontend/src/main.ts frontend/src/style.css
git commit -m "feat(ui): add file open settings modal and menu/shortcut integration"
```
