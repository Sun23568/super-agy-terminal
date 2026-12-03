# superTer 格子状态与效率增强（第一期）实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 第一期交付：格子状态灯（进行中 / 完成）与未读提醒、拖文件粘贴路径、指令面板与多行输入框、标题条 Git 分支、单格字号调整、点击终端里的文件路径用 VS Code 打开。

**Architecture:** 判断逻辑全部抽成可单测的纯模块：前端 `status.ts`、`drop-paths.ts`、`snippet-model.ts`、`font.ts`、`link-detect.ts`；后端 `internal/gitinfo`、`internal/filelink`。`pane-view.ts` / `main.ts` 只负责接线和渲染。Win32 调用（`FlashWindowEx`、`ShellExecuteW`）放在 `sys_windows.go`，`sys_other.go` 提供空实现。

**Tech Stack:** Go 1.24 / Wails v2.17.1、TypeScript / Vite / Vitest、xterm.js 6、原生 DOM + CSS。

**Spec:** [2026-12-02-pane-status-and-extras-design.md](file:///mnt/d/project/superTer/docs/superpowers/specs/2026-12-02-pane-status-and-extras-design.md)（第一期范围见 §5.8，追加需求见 §5.9）

## Global Constraints

- 零 PowerShell：`bash scripts/check-no-powershell.sh` 退出码必须为 `0`；不启动任何外部进程（Git 分支靠读文件，打开 VS Code 用 `ShellExecuteW` 打开 `vscode://` URL）。
- `state.json` 向后兼容：新字段缺失时正常读取。
- 按用户约定，改动留在工作区，暂不执行 git 提交（仓库当前没有任何提交）。
- 快捷键全部沿用 `Ctrl+Shift` 体系；新增 `Ctrl+Shift+P`（指令面板）、`Ctrl+Shift+I`（多行输入）、`Ctrl+Shift+=` / `-` / `0`（字号）。
- 暂定常量：`T_QUIET = 3000` ms、`T_ECHO = 300` ms、`MIN_ALERT_RUN = 3000` ms、`WAIT_PATTERNS = []`、`STATUS_ENABLED = true`；回车延迟 `SUBMIT_DELAY = 50` ms；字号 8~32、默认 14。
- 第一期不做"等待输入"识别，也不读日志或 transcript 做完成确认：静默满 `T_QUIET` 即判完成。`T_confirm` 和等待输入留到第二期（spec §5.8）。
- 面向用户的文案用直接陈述，遵守全局写作偏好。

Go 测试命令统一为：`export PATH="$HOME/.local/go/bin:$PATH" && cd /mnt/d/project/superTer && go test -count=1 <包>`
前端测试命令统一为：`cd /mnt/d/project/superTer/frontend && npx vitest run <文件>`

## Review Focus

1. **带空格、中文、括号的路径**：拖放和链接识别都要正确处理 `D:\我的 项目\a (1).md`（Task 4、Task 11 的测试固定）。
2. **路径后紧跟中文标点或行号**：`app.go、main.go`、`app.go:12`、`D:\x` 里盘符的冒号，三者要区分开（Task 11 测试固定）。
3. **大量输出**：`npm install` 一类持续刷屏时，状态机每个数据块只做 O(1) 记账，链接识别只在悬停时扫描当前行和续行（Task 2、Task 12 的实现约束；Task 2 加一个"1 万次 onOutput 后状态仍正确"的测试）。
4. **格子已关闭时异步结果才返回**：`ResolvePaths`、`pane:git` 的结果在格子已被移除后到达，前端直接丢弃，不能抛异常（Task 8、Task 12 测试或守卫固定）。
5. **弹窗打开期间格子退出**：指令面板或多行输入框打开时目标格子退出，发送动作提示"格子已关闭"并关闭弹窗（Task 7 固定）。

---

### Task 1: 后端 `Info.Mode` 字段

**Files:**
- Modify: `internal/pane/manager.go`（`Info` 结构、`start`）
- Modify: `frontend/src/api.ts`（`PaneInfo` 类型）
- Test: `internal/pane/manager_test.go`

**Interfaces:**
- Produces: `pane.Info.Mode string`（json `mode`，取值 `"agy"` / `"plain"`）；前端 `PaneInfo.mode: 'agy' | 'plain'`。

- [ ] **Step 1: 写失败测试** `TestInfoModeReflectsCreation`：`Create(dir, ModeAgy)` 得到 `Mode == "agy"`；`Create(dir, ModePlain)` 得到 `"plain"`；带 ConvID 的历史 `Restore` 得到 `"agy"`；无 ConvID 的历史 `Restore` 得到 `"plain"`。沿用 `manager_test.go` 现有的假 Starter 写法。
- [ ] **Step 2: 运行** `go test -count=1 ./internal/pane`，预期 FAIL（`Info` 没有 `Mode` 字段）。
- [ ] **Step 3: 实现**：在 `start` 里按 mode 设置 `info.Mode`（`ModeAgy`、`ModeResume` 设为 `"agy"`，其余设为 `"plain"`）；`api.ts` 的 `PaneInfo` 增加 `mode`。
- [ ] **Step 4: 运行** `go test -count=1 ./...`，预期 PASS。

### Task 2: 状态机纯模块 `status.ts`

**Files:**
- Create: `frontend/src/status.ts`
- Test: `frontend/src/status.test.ts`

**Interfaces:**
- Produces:
  ```ts
  export type PaneStatus = 'running' | 'done' | 'waiting'
  export type StatusState = { status: PaneStatus; lastOutput: number; lastKey: number; runStart: number; armed: boolean; unread: boolean }
  export type TickCtx = { now: number; mode: 'agy' | 'plain'; focused: boolean; windowActive: boolean; screenText: () => string }
  export const T_QUIET = 3000, T_ECHO = 300, MIN_ALERT_RUN = 3000
  export const WAIT_PATTERNS: RegExp[] = []
  export const STATUS_ENABLED = true
  export function initialStatus(now: number): StatusState          // status 'running', runStart = now
  export function onOutput(s: StatusState, now: number): StatusState
  export function onKey(s: StatusState, now: number, isEnter: boolean): StatusState
  export function onTick(s: StatusState, ctx: TickCtx): { state: StatusState; notify: boolean }
  export function clearUnread(s: StatusState): StatusState
  export function titleSummary(states: { status: PaneStatus; unread: boolean }[]): string
  ```

规则（spec §5.1、§5.7）：
- `onOutput`：输出时间距 `lastKey` 小于 `T_ECHO` 时视为回显，直接返回原状态；否则更新 `lastOutput`，并且当状态不是 `running` 时切换为 `running`、`runStart = now`。
- `onKey`：更新 `lastKey`；`isEnter` 为真时 `armed = true`。
- `onTick`：状态为 `running` 且 `now - lastOutput >= T_QUIET` 时，按以下顺序判断：`WAIT_PATTERNS` 非空、`mode === 'agy'` 且有规则匹配 `screenText()`，则为 `waiting`，否则为 `done`。只在发生这次切换时调用 `screenText()`。切换时如果 `armed && mode === 'agy' && now - runStart >= MIN_ALERT_RUN && (!focused || !windowActive)`，则 `unread = true, notify = true`。
- `titleSummary`：只统计 `unread` 的格子。没有未读时返回 `'superTer'`；有未读时返回 `'superTer — 2 完成 · 1 等待'`，数量为 0 的项省略。

- [ ] **Step 1: 写失败测试**，至少包含：
  - `starts running`：`initialStatus(0).status === 'running'`
  - `quiet after T_QUIET becomes done`：输出在 t=0，`onTick` 在 t=2999 时仍为 running，在 t=3000 时为 done
  - `echo within T_ECHO is ignored`：`onKey(t=1000)` 后 `onOutput(t=1200)`，在 t=3000 时为 done
  - `output after done restarts running`，并且 `runStart` 更新
  - `no notify before first Enter`（armed 为 false）
  - `no notify when run shorter than MIN_ALERT_RUN`
  - `notify when unfocused`、`notify when focused but window inactive`、`no notify when focused and window active`
  - `plain mode never notifies`
  - `screenText called only on transition`（传入计数函数，连续 10 次 tick 只调用 1 次）
  - `10000 outputs stay running`：1 万次 `onOutput` 后状态为 running
  - `titleSummary`：`[]` 返回 `'superTer'`；两个完成未读、一个等待未读返回 `'superTer — 2 完成 · 1 等待'`；已读不计入
- [ ] **Step 2: 运行** `npx vitest run src/status.test.ts`，预期 FAIL。
- [ ] **Step 3: 实现** `status.ts`（纯函数，不碰 DOM）。
- [ ] **Step 4: 运行**，预期 PASS。

### Task 3: 状态灯接线与任务栏闪烁

**Files:**
- Modify: `frontend/src/pane-view.ts`（状态点元素、`setStatus`、`flash`）
- Modify: `frontend/src/main.ts`（每 500 ms tick、窗口 focus/blur、标题汇总、清除未读）
- Modify: `frontend/src/style.css`（`.status-dot.running/.done/.waiting`、`.unread` 外圈、标题条闪烁 3 次的动画）
- Modify: `main.go`（`windows.Options.WindowClassName: "superTerWindow"`）
- Modify: `app.go`（绑定 `FlashTaskbar() error`）
- Modify: `sys_windows.go`、`sys_other.go`（`flashTaskbar(className string) error`）
- Modify: `frontend/src/api.ts`（`flashTaskbar`）

**Interfaces:**
- Consumes: Task 1 的 `PaneInfo.mode`；Task 2 的全部导出。
- Produces: `PaneView.setStatus(s: StatusState): void`、`PaneView.flash(): void`；Go `func (a *App) FlashTaskbar() error`。

- [ ] **Step 1: 实现 `flashTaskbar`**（Windows）：`FindWindowW("superTerWindow", nil)`，用 `GetWindowThreadProcessId` 校验进程 ID 等于 `os.Getpid()`，再调用 `FlashWindowEx`，参数为 `FLASHW_TRAY | FLASHW_TIMERNOFG`。全部通过 `syscall.NewLazyDLL("user32.dll")` 调用。非 Windows 平台返回 nil。
- [ ] **Step 2: 前端接线**：
  - `pane:data` 事件里调用 `onOutput`；终端 `onData` 里调用 `onKey`，`isEnter = data.includes('\r')`。
  - `setInterval` 每 500 ms 对每个格子调用 `onTick`。`screenText` 读取 `term.buffer.active` 可视区的文本。`windowActive` 取 `document.hasFocus()`。
  - `notify` 为真时：调用 `v.flash()`；窗口不在前台时调用 `api.flashTaskbar()`；用 `titleSummary` 的结果调用 `window.runtime.WindowSetTitle`。
  - 在 `focusPane` 里，以及在窗口 `focus` 事件中针对焦点格，调用 `clearUnread`，并刷新标题。
  - `STATUS_ENABLED` 为 false 时不渲染状态点，也不跑 tick。
- [ ] **Step 3: 验证构建**：`export PATH="$HOME/.local/go/bin:$PATH" && cd /mnt/d/project/superTer && GOOS=windows GOARCH=amd64 go vet . && go test -count=1 ./... && cd frontend && npx tsc --noEmit && npx vitest run`，预期全部通过。

### Task 4: 拖放路径纯模块 `drop-paths.ts`

**Files:**
- Create: `frontend/src/drop-paths.ts`
- Test: `frontend/src/drop-paths.test.ts`

**Interfaces:**
- Produces: `export function formatDropped(paths: string[], mode: 'agy' | 'plain'): string`

规则（spec §5.2、§5.7）：
- agy 模式：`X:\a\b` 转为 `/mnt/x/a/b`；`\\wsl.localhost\AgentDeck\…` 和 `\\wsl$\AgentDeck\…`（发行版名不区分大小写）转为 `/…`；其他 UNC 路径原样保留。转换后的路径只含 `[A-Za-z0-9/._\-~+@:]` 时原样输出，否则用单引号包裹，路径里的 `'` 写成 `'\''`。
- plain 模式：保留 Windows 路径；含空格或 `&^%()!;,=` 中任意字符时用双引号包裹。
- 多个路径用空格连接，末尾补一个空格；输入为空数组时返回 `''`。

- [ ] **Step 1: 写失败测试**：
  - `formatDropped(['D:\\project\\a.go'], 'agy') === '/mnt/d/project/a.go '`
  - `formatDropped(['D:\\我的 项目\\a (1).md'], 'agy') === "'/mnt/d/我的 项目/a (1).md' "`
  - `formatDropped(["C:\\it's\\x"], 'agy') === "'/mnt/c/it'\\''s/x' "`
  - `formatDropped(['\\\\wsl.localhost\\AgentDeck\\home\\a.txt'], 'agy') === '/home/a.txt '`
  - `formatDropped(['\\\\wsl$\\agentdeck\\home\\a'], 'agy') === '/home/a '`
  - `formatDropped(['\\\\server\\share\\a'], 'agy') === '\\\\server\\share\\a '`
  - `formatDropped(['D:\\a b\\c'], 'plain') === '"D:\\a b\\c" '`
  - `formatDropped(['D:\\a&b'], 'plain') === '"D:\\a&b" '`
  - `formatDropped(['D:\\a', 'D:\\b'], 'agy') === '/mnt/d/a /mnt/d/b '`
  - `formatDropped([], 'agy') === ''`
- [ ] **Step 2: 运行**，预期 FAIL。**Step 3: 实现**。**Step 4: 运行**，预期 PASS。

### Task 5: 拖放接线

**Files:**
- Modify: `main.go`（`DragAndDrop: &options.DragAndDrop{EnableFileDrop: true, DisableWebViewDrop: true}`）
- Modify: `frontend/src/main.ts`、`frontend/src/style.css`（`.pane.drop-file` 高亮边框）

**Interfaces:**
- Consumes: Task 4 的 `formatDropped`；`PaneView.term`、`PaneView.info.mode`。

- [ ] **Step 1: 实现**：
  - 调用 `window.runtime.OnFileDrop((x, y, paths) => …, false)`。用 `document.elementFromPoint(x, y)?.closest('.pane')` 的 `dataset.paneId` 找目标格子，找不到时用 `focused`。
  - 任何弹窗（选目录、指令面板、多行输入）打开时直接忽略这次拖放。
  - 找到目标后先 `focusPane(id)`，再 `v.term.paste(formatDropped(paths, v.info.mode))`。
  - 在 `#main` 上监听 `dragover` / `dragleave` / `drop`：只在 `e.dataTransfer.types.includes('Files')` 时给落点格子加 `drop-file` 类，结束时移除。标题条拖动（text/plain）的行为保持不变。
- [ ] **Step 2: 验证构建**（同 Task 3 Step 3 的命令）。

### Task 6: 指令存储（后端）

**Files:**
- Modify: `internal/state/state.go`
- Modify: `app.go`
- Modify: `frontend/src/api.ts`
- Test: `internal/state/state_test.go`、`app_test.go`

**Interfaces:**
- Produces:
  - `type Snippet struct { Title string \`json:"title"\`; Text string \`json:"text"\` }`
  - `State.Snippets []Snippet \`json:"snippets"\``（不加 omitempty）、`State.SnippetsSeeded bool \`json:"snippetsSeeded,omitempty"\``
  - `var DefaultSnippets = []Snippet{{"继续", "继续"}, {"运行测试并修复失败项", "运行测试并修复失败项"}, {"/compact", "/compact"}}`
  - `func (a *App) ListSnippets() []Snippet`：`SnippetsSeeded` 为 false 时写入默认值，置 true 并保存；总是返回非 nil 切片。
  - `func (a *App) SaveSnippets(list []Snippet) error`：整表覆盖、在 `stMu` 下保存，并去掉标题和内容都为空的项。
  - 前端：`api.listSnippets(): Promise<Snippet[]>`、`api.saveSnippets(list): Promise<void>`

- [ ] **Step 1: 写失败测试**：`TestListSnippetsSeedsOnce`（首次返回 3 条默认指令；`SaveSnippets([])` 后再次 `ListSnippets` 返回空切片，没有重新写入默认值）；`TestSaveSnippetsPersists`（保存后用 `state.Load` 读回内容一致）；`TestLegacyStateWithoutSnippets`（旧版 JSON 只有 `lastDir` 时可以正常加载）。
- [ ] **Step 2: 运行** `go test -count=1 . ./internal/state`，预期 FAIL。**Step 3: 实现**。**Step 4: 运行**，预期 PASS。

### Task 7: 指令面板、多行输入框与新快捷键

**Files:**
- Create: `frontend/src/snippet-model.ts`、`frontend/src/snippet-model.test.ts`
- Create: `frontend/src/snippet-palette.ts`、`frontend/src/composer.ts`
- Modify: `frontend/src/keys.ts`、`frontend/src/keys.test.ts`
- Modify: `frontend/src/main.ts`（实例化、`onAction`、右键菜单项、Esc 处理、`inert`）
- Modify: `frontend/src/style.css`

**Interfaces:**
- Consumes: Task 6 的 `api.listSnippets` / `api.saveSnippets`。
- Produces:
  - `Action` 新增 `'palette' | 'composer' | 'fontUp' | 'fontDown' | 'fontReset'`。映射为：`KeyP` 对应 palette，`KeyI` 对应 composer，`Equal` / `NumpadAdd` 对应 fontUp，`Minus` / `NumpadSubtract` 对应 fontDown，`Digit0` / `Numpad0` 对应 fontReset。这 5 个动作在 `isModalAllowedAction` 中都返回 false。
  - `snippet-model.ts`：`filterSnippets(list: Snippet[], q: string): Snippet[]`（对标题和内容做不区分大小写的子串匹配，空查询返回全部）、`clampIndex(i: number, len: number): number`（len 为 0 时返回 -1）。
  - `main.ts` 内的 `sendText(id: string, text: string, submit: boolean): Promise<boolean>`：格子不存在时返回 false；存在时先 `term.paste(text)`，`submit` 为真时等待 50 ms 再 `api.writePane(id, '\r')`。

- [ ] **Step 1: 写失败测试**：`keys.test.ts` 为 5 个新快捷键各写一条 `actionFor` 用例（包括 `NumpadAdd`），并把它们加入 modal 返回 false 的列表；`snippet-model.test.ts` 测 `filterSnippets` 的大小写不敏感、按内容命中、空查询，以及 `clampIndex(5, 3) === 2`、`clampIndex(0, 0) === -1`。
- [ ] **Step 2: 运行**，预期 FAIL。**Step 3: 实现两个纯模块和 keys 改动**，运行测试，预期 PASS。
- [ ] **Step 4: 实现 `SnippetPalette`**，形态参照 `dir-picker.ts`：
  - 挂在 `document.body` 上，打开时 `main.inert = true`，关闭时恢复并 `focusPane(focused)`。
  - 搜索框、列表、`↑` / `↓` 选择；`Enter` 调用 `sendText(…, true)`，`Shift+Enter` 调用 `sendText(…, false)`。
  - 列表项悬停时显示"编辑"、"删除"，底部有"新增指令"；编辑视图为标题输入框加多行内容框，带"保存"、"取消"。每次改动后调用 `api.saveSnippets`。
- [ ] **Step 5: 实现 `Composer`**：
  - 浮层挂在 `document.body` 上，位置按当前格子 `el.getBoundingClientRect()` 贴在格子底部，打开时 `main.inert = true`。
  - `Ctrl+Enter` 调用 `sendText(…, true)` 并关闭，`Esc` 关闭。草稿存在 `Map<paneId, string>` 里，发送或格子关闭时删除。
  - "存为指令"按钮：把当前内容追加到列表，标题取首行前 20 个字符，然后保存。
  - `sendText` 返回 false 时，`toast('格子已关闭')` 并关闭弹窗。
- [ ] **Step 6: 接线**：`onAction` 处理 palette / composer；右键菜单加"指令面板（Ctrl+Shift+P）"、"多行输入（Ctrl+Shift+I）"；全局 keydown 的 Esc 分支同时处理两个新弹窗；拖放守卫（Task 5）也认这两个弹窗。
- [ ] **Step 7: 验证构建**（同 Task 3 Step 3 的命令）。

### Task 8: Git 分支读取 `internal/gitinfo` 与推送

**Files:**
- Create: `internal/gitinfo/gitinfo.go`、`internal/gitinfo/gitinfo_test.go`
- Modify: `app.go`（轮询协程、`RefreshGit` 绑定、`pane:git` 事件）
- Modify: `frontend/src/api.ts`、`frontend/src/pane-view.ts`、`frontend/src/main.ts`、`frontend/src/style.css`

**Interfaces:**
- Produces:
  - `func FindGitDir(dir string) (string, error)`：从 dir 逐级向上找 `.git`。`.git` 是目录就直接返回；是文件就解析 `gitdir: <path>`，相对路径以 `.git` 文件所在目录为基准。找不到时返回 `ErrNotRepo`。
  - `func Branch(gitDir string) (string, error)`：读 `HEAD`。`ref: refs/heads/<name>` 返回 `<name>`；内容为 40 位 SHA 时返回前 7 位。
  - `func (a *App) RefreshGit(id string)`：读取该格子的分支，结果变化时发送事件。
  - 事件 `pane:git`，载荷 `{id: string, branch: string}`（非仓库时 `branch` 为 `""`）。
  - 前端 `PaneView.setBranch(branch: string)`：在目录前显示 `⎇ <branch>`，为空时隐藏。

- [ ] **Step 1: 写失败测试**（在 `t.TempDir()` 里造目录结构）：普通仓库的子目录返回 `main`；worktree 的 `.git` 文件写相对 `gitdir:` 时能解析，返回 `feat/x`；分离头指针返回 7 位 SHA；非仓库返回 `ErrNotRepo`；dir 为空串返回 `ErrNotRepo`。
- [ ] **Step 2: 运行** `go test -count=1 ./internal/gitinfo`，预期 FAIL。**Step 3: 实现**。**Step 4: 运行**，预期 PASS。
- [ ] **Step 5: 接线**：
  - `startup` 里启动每 5 秒一次的轮询，遍历 `a.mgr.List()`；以 `\\` 开头的目录跳过轮询。
  - 每个格子缓存 gitDir 和上次的分支，只在分支变化时发送 `pane:git`。单次读取放在 goroutine 里，超过 500 ms 就放弃。
  - 新建格子后立即刷新一次；前端 `focusPane` 时调用 `api.refreshGit(id)`。
  - 前端收到 `pane:git` 时，`views.get(id)` 不存在就直接丢弃。
- [ ] **Step 6: 验证构建**（同 Task 3 Step 3 的命令）。

### Task 9: 单格字号

**Files:**
- Create: `frontend/src/font.ts`、`frontend/src/font.test.ts`
- Modify: `frontend/src/pane-view.ts`、`frontend/src/main.ts`、`frontend/src/style.css`

**Interfaces:**
- Produces:
  - `export const FONT_MIN = 8, FONT_MAX = 32, FONT_DEFAULT = 14, WHEEL_STEP = 100`
  - `export function clampFont(n: number): number`
  - `export function accumulateWheel(acc: number, deltaY: number): { acc: number; steps: number }`：累计滚动量，每满 `WHEEL_STEP` 产生一级（向上滚为放大，即 `deltaY < 0` 时 steps 为正），返回剩余量。
  - `PaneView.setFontSize(n: number): void`：设置 `term.options.fontSize`、显式调用 `scheduleFit()`、在右上角显示字号 1 秒。另有 `PaneView.fontSize` 只读属性。

- [ ] **Step 1: 写失败测试**：`clampFont(7) === 8`、`clampFont(40) === 32`；`accumulateWheel(0, -100)` 返回 `{acc: 0, steps: 1}`；`accumulateWheel(0, -30)` 返回 `{acc: -30, steps: 0}`；`accumulateWheel(-80, -30)` 返回 `{acc: -10, steps: 1}`；`accumulateWheel(0, 250)` 返回 `{acc: 50, steps: -2}`。
- [ ] **Step 2: 运行**，预期 FAIL。**Step 3: 实现** `font.ts`。**Step 4: 运行**，预期 PASS。
- [ ] **Step 5: 接线**：
  - 在格子 `body` 上注册捕获阶段、`{passive: false}` 的 `wheel` 监听：`ctrlKey` 为真时 `preventDefault` + `stopPropagation`，调用 `accumulateWheel` 后再 `setFontSize`。
  - `onAction` 处理 fontUp / fontDown / fontReset，作用于焦点格。
  - 右键菜单加"恢复默认字号"。
- [ ] **Step 6: 验证构建**（同 Task 3 Step 3 的命令）。

### Task 10: 路径解析与打开 VS Code（后端 `internal/filelink`）

**Files:**
- Create: `internal/filelink/filelink.go`、`internal/filelink/filelink_test.go`
- Modify: `app.go`、`sys_windows.go`、`sys_other.go`、`frontend/src/api.ts`

**Interfaces:**
- Produces:
  - `func ToWindows(baseDir, p string) (string, bool)`：`file:///mnt/d/x` 和 `file:///D:/x` 先去掉前缀并做 URL 解码；`/mnt/<盘>/x` 转为 `<盘大写>:\x`；`D:/x` 和 `D:\x` 统一用反斜杠；其他 `/` 开头的路径转为 `\\wsl.localhost\AgentDeck\…`；相对路径与 baseDir 拼接后 `filepath.Clean`（Windows 语义，测试中用字符串比较）。无法换算时返回 false。
  - `func VSCodeURL(winPath string, line, col int) string`：返回 `vscode://file/` 加正斜杠路径，`line > 0` 时追加 `:line`，`col > 0` 时再追加 `:col`；路径中的空格、`#`、`%` 做百分号编码。
  - `func (a *App) ResolvePaths(paneID string, candidates []string) []string`：与入参等长；候选存在（文件或目录）时返回 Windows 绝对路径，否则返回 `""`；结果按 `paneID + 绝对路径` 缓存 30 秒；每个 `os.Stat` 超过 300 ms 视为不存在；格子不存在时全部返回 `""`。
  - `func (a *App) OpenInEditor(winPath string, line, col int) error`：调用 `openURL(VSCodeURL(…))`。
  - `sys_windows.go`：`openURL(u string) error` 使用 `shell32.ShellExecuteW(0, "open", u, nil, nil, SW_SHOWNORMAL)`，返回值 ≤ 32 时报错；`sys_other.go` 返回 nil。

- [ ] **Step 1: 写失败测试**：
  - `ToWindows("D:\\proj", ".worktrees/a/Makefile")` 返回 `"D:\\proj\\.worktrees\\a\\Makefile", true`
  - `ToWindows("D:\\proj", "../x.go")` 返回 `"D:\\x.go", true`
  - `ToWindows("", "/mnt/d/project/superTer/app.go")` 返回 `"D:\\project\\superTer\\app.go", true`
  - `ToWindows("", "file:///mnt/d/a%20b.md")` 返回 `"D:\\a b.md", true`
  - `ToWindows("", "D:/a/b")` 返回 `"D:\\a\\b", true`
  - `ToWindows("", "/home/agentdeck/x")` 返回 `"\\\\wsl.localhost\\AgentDeck\\home\\agentdeck\\x", true`
  - `ToWindows("", "rel.go")` 返回 `"", false`（baseDir 为空）
  - `VSCodeURL("D:\\a b\\c.go", 12, 0) === "vscode://file/D:/a%20b/c.go:12"`
  - `VSCodeURL("D:\\x", 0, 0) === "vscode://file/D:/x"`
  - 用 `t.TempDir()` 测 `ResolvePaths`：存在的文件返回绝对路径，不存在的返回 `""`，结果长度与入参一致，未知 paneID 时全部返回 `""`。为便于测试，App 上可注入格子目录查询函数。
- [ ] **Step 2: 运行**，预期 FAIL。**Step 3: 实现**。**Step 4: 运行** `go test -count=1 ./...`，预期 PASS。

### Task 11: 终端路径识别纯模块 `link-detect.ts`

**Files:**
- Create: `frontend/src/link-detect.ts`、`frontend/src/link-detect.test.ts`

**Interfaces:**
- Produces:
  ```ts
  export type Cell = { row: number; col: number }            // 0 起始，row 为 lines 下标
  export type Candidate = { path: string; line: number; col: number; start: Cell; end: Cell } // end 为包含的最后一格
  export function findCandidates(lines: string[], row: number, cols: number): Candidate[]
  ```
  `lines` 为当前行加上前后最多 3 行（调用方保证下标对应），`row` 是悬停行的下标，返回所有覆盖到 `row` 的候选。

规则（spec §5.9）：
- 片段边界为空白、`、，。；：（）「」【】`、英文 `,`、`()[]<>`、`"'` 和反引号。去掉片段末尾的 `.`、`:`。
- 识别为路径的条件，满足其一即可：含 `/` 或 `\`；以 `./`、`../` 开头；形如 `name.ext`（ext 为 1~8 位字母或数字，且 name 不全是数字）。`http(s)://` 开头的片段不识别。
- 行号后缀：`:12`、`:12:3`、`#L12`、`#L12-L20` 从 path 中剥离，写入 `line` / `col`。盘符 `D:` 不当作行号处理。
- `file://` 前缀保留在 path 中，交给后端处理。
- 跨行：片段到达行尾（其后只剩空白，或该行长度达到 `cols - 1` 以上）时，取下一行去掉前导空白后的第一个片段拼接，最多拼 3 行。同时保留拼接前的单行片段作为候选，最终由后端存在性校验决定用哪个。
- 列号按字符计算，CJK 宽字符算 2 列（用 `/[\u1100-\u115F\u2E80-\uA4CF\uAC00-\uD7A3\uF900-\uFAFF\uFE30-\uFE4F\uFF00-\uFF60\uFFE0-\uFFE6]/` 判断）。

- [ ] **Step 1: 写失败测试**，至少包含：
  - 用户实例（来自 spec §5.9）：
    ```ts
    const lines = [
      '配置模板：.worktrees/united-imaging-token-sync/tools/a/Makefile、.worktrees/united-imaging-   ',
      '  token-sync/tools/a/README.md',
    ]
    ```
    在 `row=0` 时能得到 `path === '.worktrees/united-imaging-token-sync/tools/a/Makefile'`，以及拼接后的 `'.worktrees/united-imaging-token-sync/tools/a/README.md'`，后者的 `start.row === 0`、`end.row === 1`。
  - `'看 app.go:12 和 main.go'`：得到 `app.go`（line 12）和 `main.go`。
  - `'D:\\proj\\a.go:3:5'`：path 为 `D:\\proj\\a.go`，line 3，col 5。
  - `'[x](file:///mnt/d/a.md#L10-L20)'`：path 为 `file:///mnt/d/a.md`，line 10。
  - `'版本 1.2 和 https://x.com/a.js'`：结果为空。
  - `'看看 我的/a.go'`：path 为 `我的/a.go`，`start.col === 5`（"看看"占 4 列，加 1 个空格）。
  - `'句末 a.go.'`：path 为 `a.go`。
- [ ] **Step 2: 运行**，预期 FAIL。**Step 3: 实现**。**Step 4: 运行**，预期 PASS。

### Task 12: 链接接线

**Files:**
- Modify: `frontend/src/pane-view.ts`、`frontend/src/main.ts`

**Interfaces:**
- Consumes: Task 10 的 `api.resolvePaths` / `api.openInEditor`；Task 11 的 `findCandidates`。

- [ ] **Step 1: 实现**：
  - `term.registerLinkProvider({ provideLinks(y, cb) {…} })`：读取 `y-1` 行及其前后各 3 行，调用 `findCandidates`。把候选的 path 去重后调用 `api.resolvePaths(this.id, paths)`。过滤掉结果为空的候选，按 xterm 1 起始坐标生成 `ILink[]`（`range.start/end` 可以跨行）。`activate` 时调用 `api.openInEditor(resolved, line, col)`，失败时 `toast('无法用 VS Code 打开：' + resolved)`。
  - 同一行同一文本的解析结果在前端缓存 30 秒，避免悬停时重复请求。
  - 格子已 dispose 时 `cb(undefined)`。
  - 在 Terminal 选项里加 `linkHandler: { activate: (_e, uri) => … }`，处理 OSC 8 链接：`file://` 链接走同样的解析和打开流程，其他协议忽略。
- [ ] **Step 2: 验证构建**（同 Task 3 Step 3 的命令）。

### Task 13: 收尾验证

- [ ] **Step 1: 全量测试与审计**：`export PATH="$HOME/.local/go/bin:$PATH" && cd /mnt/d/project/superTer && go test -count=1 ./... && GOOS=windows GOARCH=amd64 go vet . && bash scripts/check-no-powershell.sh && cd frontend && npx tsc --noEmit && npx vitest run`，预期全部通过，审计脚本退出码为 0。
- [ ] **Step 2: 构建**：`bash scripts/build.sh`，预期生成 `build/bin/superTer.exe`。
- [ ] **Step 3: 交给用户在 Windows 上手测**，清单如下：
  1. 两个 agy 格子，让其中一个跑 10 秒以上的任务，然后切到另一个格子：任务结束时标题条闪烁、状态点变绿、窗口标题出现"1 完成"。切到浏览器重复一次，任务栏应闪烁。
  2. 拖一个带空格的文件进 agy 格子和 cmd 格子，各自粘贴出正确的路径格式。
  3. 用 `Ctrl+Shift+P` 发送"继续"；用 `Ctrl+Shift+I` 写两行文字后按 `Ctrl+Enter` 发送。
  4. 在 worktree 目录开一个格子，标题条显示分支；在外部切换分支，5 秒内更新。
  5. `Ctrl+滚轮` 和 `Ctrl+Shift+=` / `-` / `0` 调整字号，确认 `Ctrl+Shift+I` 没有打开 DevTools。
  6. 让 agy 输出一段包含相对路径和跨行长路径的回复，悬停时出现下划线，点击后 VS Code 打开文件并跳到对应行。
