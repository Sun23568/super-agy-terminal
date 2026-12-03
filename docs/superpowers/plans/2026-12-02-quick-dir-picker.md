# superTer 快速选目录实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 `superTer` 新增居中快捷选目录弹窗（支持「打开过」与「新增」两种模式），持久化最近使用目录并接入 `Ctrl+Shift+O` 与右键菜单。

**Architecture:** Go 后端在 `internal/state` 中扩展最近目录列表（去重、置顶、移除与首次历史导入）并在 `app.go` 暴露查询、移除与路径校验绑定；前端将筛选与键盘索引抽离到纯逻辑模块 `dir-picker-model.ts`，由 `dir-picker.ts` 渲染居中弹窗并接入 `main.ts`、`keys.ts` 与 `style.css`。

**Tech Stack:** Go 1.24 / Wails v2、TypeScript / Vite / Vitest、原生 DOM + CSS。

**Spec:** [2026-12-02-quick-dir-picker-design.md](file:///mnt/d/project/superTer/docs/superpowers/specs/2026-12-02-quick-dir-picker-design.md)

## Global Constraints

- 零 PowerShell：全程仅使用 Go 标准库与 Wails `OpenDirectoryDialog`，`bash scripts/check-no-powershell.sh` 必须退出码 `0`。
- 向后兼容旧版 `state.json`（仅有 `lastDir` 字段时正常读取并自动补齐最近目录）。
- 按用户约定保留改动在工作区，暂不执行 git 提交。
- 面向用户的文案保持直接陈述，遵守全局直接写作偏好。

## Review Focus

1. **移除历史目录后回弹**：用户从「打开过」移除某个存在于 `history.json` 的目录后，再次打开弹窗该目录保持移除状态（通过 `SeededFromHistory` 一次性导入解决，在 Task 1 & Task 2 测试固定）。
2. **路径大小写与斜杠重复**：`D:\Project\superTer\` 与 `d:/project/superter` 视为同一目录，再次打开时置顶且仅保留一条（在 Task 1 测试固定）。
3. **带双引号的粘贴路径**：Windows 资源管理器「复制文件地址」常带首尾双引号（如 `"D:\project\superTer"`），`CleanDir` / `ValidateDir` 需先去除首尾双引号再校验，且对文件或不存在路径返回清晰错误（在 Task 1 & Task 2 测试固定）。
4. **旧版 `state.json` 升级**：仅有 `lastDir` 字段时，首次启动自动将 `lastDir` 与 `history.json` 中的目录合并到 `recentDirs`（在 Task 2 测试固定）。
5. **键盘筛选与索引越界**：搜索词缩减或清空列表时，当前高亮索引自动夹紧到合法范围或 `-1`，避免回车触发错误条目（在 Task 3 测试固定）。

---

### Task 1: 扩展 `internal/state` 最近目录管理

**Files:**
- Modify: `internal/state/state.go`
- Test: `internal/state/state_test.go`

**Interfaces:**
- Consumes: 标准库 `encoding/json`、`os`、`path/filepath`、`strings`
- Produces:
  - `const MaxRecentDirs = 30`
  - `type State struct { LastDir string; RecentDirs []string; SeededFromHistory bool }`
  - `func CleanDir(dir string) string`
  - `func NormalizeDirKey(dir string) string`
  - `func (s *State) AddRecent(dir string, max int) bool`
  - `func (s *State) RemoveRecent(dir string) bool`
  - `func (s *State) SeedRecent(dirs []string, max int) bool`

- [ ] **Step 1: 在 `internal/state/state_test.go` 编写失败测试**

覆盖以下行为：
- `TestCleanDirAndNormalizeKey`：去除首尾空白、首尾双引号与末尾斜杠；保留 `D:\` 与 `/`；大小写与斜杠方向归一。
- `TestAddRecentDeduplicatesMovesToFrontAndCaps`：新目录置顶、同步更新 `LastDir`；同目录大小写/斜杠变体去重并置顶；超出 `max` 时淘汰末尾项。
- `TestRemoveRecent`：按归一化 key 移除指定目录，移除不存在目录返回 `false`。
- `TestSeedRecentPreservesExistingOrderAndCaps`：已有 `RecentDirs` 优先保持在前，追加未收录目录并去重与截断。

- [ ] **Step 2: 运行 `go test ./internal/state` 确认 RED**

Run: `export PATH="$HOME/.local/go/bin:$PATH" && cd /mnt/d/project/superTer && go test -v ./internal/state`
Expected: FAIL（新增符号未定义）

- [ ] **Step 3: 在 `internal/state/state.go` 实现上述类型与方法**

保持 `Load` / `Save` 原子写不变，JSON 字段为 `lastDir`、`recentDirs`、`seededFromHistory`。

- [ ] **Step 4: 运行 `go test ./internal/state` 确认 GREEN**

Run: `export PATH="$HOME/.local/go/bin:$PATH" && cd /mnt/d/project/superTer && go test -v ./internal/state`
Expected: PASS

---

### Task 2: 在 `app.go` 暴露目录查询、移除、校验绑定并接入自动记录

**Files:**
- Modify: `app.go`
- Create: `app_test.go`

**Interfaces:**
- Consumes: `state.State`、`state.MaxRecentDirs`、`state.CleanDir`、`state.Save`、`history.Store.List`
- Produces (Wails bindings on `*App`):
  - `func (a *App) ListRecentDirs() []string`
  - `func (a *App) RemoveRecentDir(dir string) error`
  - `func (a *App) ValidateDir(dir string) (string, error)`
  - 内部辅助：`func (a *App) seedRecentDirs()`、`func (a *App) recordDir(dir string)`

- [ ] **Step 1: 在 `app_test.go` 编写失败测试**

覆盖以下行为（直接构造 `ready` 已关闭的 `App` 并使用 `t.TempDir()`，无需 Wails 运行时）：
- `TestValidateDir`：空串报错；不存在路径报错；指向普通文件报错；存在目录（含首尾双引号与末尾斜杠）返回清理后的路径。
- `TestSeedRecentDirsFromLegacyStateAndHistory`：旧版仅有 `LastDir` 的 `state.json` 结合 `history.Store` 记录，首次 `seedRecentDirs` 按 `LastDir` + 历史倒序去重写入并标记 `SeededFromHistory = true`；移除某目录后再次调用 `seedRecentDirs` 保持已移除状态。
- `TestListAndRemoveRecentDirs`：`recordDir` 写入并持久化到 `state.json`，`ListRecentDirs` 返回副本，`RemoveRecentDir` 移除并持久化。

- [ ] **Step 2: 运行 `go test -v .` 确认 RED**

Run: `export PATH="$HOME/.local/go/bin:$PATH" && cd /mnt/d/project/superTer && go test -v .`
Expected: FAIL（方法未定义）

- [ ] **Step 3: 在 `app.go` 实现绑定并接入生命周期**

- `startup()` 在加载 `a.st` 与 `a.hist` 后调用 `a.seedRecentDirs()`。
- `CreatePane()` 与 `RestoreFromHistory()`（当 `!focus && err == nil && info.Dir != ""`）调用 `a.recordDir(...)` 置顶写入 `RecentDirs` 与 `LastDir`。
- 实现 `ListRecentDirs()`、`RemoveRecentDir(dir)`、`ValidateDir(dir)`（均先 `a.wait()`）。

- [ ] **Step 4: 运行 `go test -count=1 ./...` 确认 GREEN**

Run: `export PATH="$HOME/.local/go/bin:$PATH" && cd /mnt/d/project/superTer && go test -count=1 ./...`
Expected: 所有测试包 PASS

---

### Task 3: 前端选目录纯逻辑模块 `dir-picker-model.ts`

**Files:**
- Create: `frontend/src/dir-picker-model.ts`
- Create: `frontend/src/dir-picker-model.test.ts`

**Interfaces:**
- Consumes: `dirDisplayName`, `normalizeDirKey` from `frontend/src/history-groups.ts`
- Produces:
  - `export type PickerMode = 'recent' | 'add'`
  - `export type DirItem = { path: string; label: string; key: string }`
  - `export function toDirItems(paths: string[]): DirItem[]`
  - `export function filterDirItems(items: DirItem[], query: string): DirItem[]`
  - `export function moveActiveIndex(current: number, delta: number, count: number): number`
  - `export function clampActiveIndex(current: number, count: number): number`

- [ ] **Step 1: 在 `frontend/src/dir-picker-model.test.ts` 编写失败测试**

覆盖：
- `toDirItems`：过滤空字符串、按 `normalizeDirKey` 去重、生成 `label`（最后一级目录名）与 `path`。
- `filterDirItems`：空查询原样返回；按目录名或完整路径子串忽略大小写匹配。
- `moveActiveIndex` / `clampActiveIndex`：空列表返回 `-1`；上下循环移动；列表缩短时夹紧到最后一项。

- [ ] **Step 2: 运行 `npx vitest run src/dir-picker-model.test.ts` 确认 RED**

Run: `cd /mnt/d/project/superTer/frontend && npx vitest run src/dir-picker-model.test.ts`
Expected: FAIL（模块不存在）

- [ ] **Step 3: 实现 `frontend/src/dir-picker-model.ts`**

复用 `dirDisplayName` 与 `normalizeDirKey`，保持纯函数无 DOM 依赖。

- [ ] **Step 4: 运行 `npx vitest run src/dir-picker-model.test.ts` 确认 GREEN**

Run: `cd /mnt/d/project/superTer/frontend && npx vitest run src/dir-picker-model.test.ts`
Expected: PASS

---

### Task 4: 居中选目录弹窗 UI 与主程序接入

**Files:**
- Create: `frontend/src/dir-picker.ts`
- Modify: `frontend/src/api.ts`
- Modify: `frontend/src/keys.ts`
- Modify: `frontend/src/main.ts`
- Modify: `frontend/src/style.css`

**Interfaces:**
- Consumes: `api.listRecentDirs`, `api.removeRecentDir`, `api.validateDir`, `api.pickDirectory`, `dir-picker-model.ts`
- Produces:
  - `export class DirPicker`（`readonly el: HTMLElement`、`open: boolean`、`toggle()`、`show(mode?: PickerMode)`、`hide()`）

- [ ] **Step 1: 在 `frontend/src/api.ts` 补充后端绑定调用**

增加 `listRecentDirs(): Promise<string[]>`、`removeRecentDir(dir: string): Promise<void>`、`validateDir(dir: string): Promise<string>`。

- [ ] **Step 2: 实现 `frontend/src/dir-picker.ts`**

- 居中弹窗 + 半透明遮罩（点击遮罩或按 `Esc` 关闭并回调 `onClose` 恢复终端焦点）。
- 顶部标题「选择目录」+ 双模式切换按钮「打开过」/「新增」+ 关闭按钮 `×`。
- 「打开过」模式：搜索输入框自动聚焦，`↑`/`↓` 切换高亮，`Enter` 打开高亮目录，鼠标点击打开，悬停显示「移除」按钮调用 `api.removeRecentDir` 并刷新列表；空态提供「去新增目录」快捷按钮。
- 「新增」模式：路径输入框 +「打开」按钮（调用 `api.validateDir` 校验，成功则回调 `onPick(validPath)` 并关闭，失败则在弹窗内显示红色提示）+「浏览文件夹…」按钮（调用 `api.pickDirectory`，有结果则回调 `onPick(dir)` 并关闭）。

- [ ] **Step 3: 接入 `frontend/src/main.ts`、`frontend/src/keys.ts` 与 `frontend/src/style.css`**

- `main.ts`：挂载 `DirPicker`；`openDir`（`Ctrl+Shift+O`）改为切换 `dirPicker`，打开时自动收起 `history` 侧边栏（打开 `history` 时同步关闭 `dirPicker`）；`focusPane` 在 `dirPicker.open` 时跳过抢焦点；右键菜单新增「选择目录新建 (`Ctrl+Shift+O`)」；全局 `Escape` 监听支持关闭 `dirPicker`。
- `keys.ts`：保持 `Ctrl+Shift+O` 在输入框内也可触发关闭/切换。
- `style.css`：新增 `.dir-picker-backdrop`、`.dir-picker`、模式标签、列表高亮、悬停移除按钮与内联错误样式。

- [ ] **Step 4: 运行前端类型检查与全量单元测试**

Run: `cd /mnt/d/project/superTer/frontend && npx tsc --noEmit && npx vitest run`
Expected: 退出码 `0`，全部测试通过

---

### Task 5: 全量验证与重新打包 `superTer.exe`

**Files:**
- Artifact: `build/bin/superTer.exe`（同步包含之前在 `main.go` 改好的默认最大化配置）

- [ ] **Step 1: 运行 Go 与前端全量测试**

Run: `export PATH="$HOME/.local/go/bin:$PATH" && cd /mnt/d/project/superTer && go test -count=1 ./... && cd frontend && npx tsc --noEmit && npx vitest run`
Expected: 退出码 `0`

- [ ] **Step 2: 执行 Windows 交叉打包**

Run: `bash /mnt/d/project/superTer/scripts/build.sh`
Expected: 退出码 `0`，产出最新 `build/bin/superTer.exe`

- [ ] **Step 3: 执行 PowerShell 禁用检查**

Run: `bash /mnt/d/project/superTer/scripts/check-no-powershell.sh`
Expected: 退出码 `0`
