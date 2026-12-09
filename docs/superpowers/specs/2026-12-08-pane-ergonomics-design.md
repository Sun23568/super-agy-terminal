# superTer 输入清空、原地切换目录与误退出重进对话设计

日期：2026-12-08

## 1. 目的与背景

日常在 `superTer` 中同时使用多个 `agy` 格子推进开发任务时，存在三处高频交互摩擦：

1. **输错一段话后清空繁琐**：在终端 `agy` 输入框里打错一整段内容时，缺少一键清空输入框全部内容的快捷键，只能长按退格逐字删除；`Ctrl+Shift+I` 多行输入浮层同样缺少一键清空草稿与附件的快捷操作。
2. **已有格子无法原地更改工作目录**：目前的 `Ctrl+Shift+O` 目录选择器（[dir-picker.ts](file:///mnt/d/project/superTer/frontend/src/dir-picker.ts)）仅用于新建一个格子。实际使用中经常出现“在某个格子里聊到一半发现目录选错了”的情况，只能新开一格再手动关闭旧格，丢失原布局位置与当前对话。
3. **误按 `Ctrl+C` 退出 `agy` 后难以回到原对话**：`agy` 格子通过 `cmd.exe /k agy` 启动（[manager.go](file:///mnt/d/project/superTer/internal/pane/manager.go)）。误按两次 `Ctrl+C` 退出 `agy` 后，格子停留在 `cmd>` 提示符（或卡在 `Terminate batch job (Y/N)?`），而后端 `m.conv` 仍把该 `convId` 记作已打开；此时点历史侧边栏只会聚焦回这个停在 `cmd>` 的格子，必须先关闭整个格子再去历史记录里重新找回。

本次按用户选定的**方案 A**，围绕“原地热替换格子会话 + 轻量 `agy` 存活感知 + 快捷清空输入”落地这三项能力。

## 2. 目标、范围与反目标

### 目标

1. **一键清空输入（`Ctrl+Shift+Backspace`）**：在终端 `agy` 输入框、多行输入浮层（`Composer`）以及干净 `cmd` 格子里，按下快捷键即可一次性清空当前未发送的全部输入内容，避免逐字退格。
2. **原地更改工作目录并带走对话（`Ctrl+Shift+G` / 点击标题栏路径 / 右键菜单）**：复用快捷目录选择器原地切换当前格子的工作目录，保持格子在布局中的位置、分屏比例、颜色与放大态，同步更新标题条路径、Git 分支/worktree、文件点击跳转基准目录与历史记录，并将正在进行的 `agy` 对话一起带过去。
3. **`Ctrl+C` 退出后原地一键重进对话（退出提示条 / `Ctrl+Shift+R` / 右键菜单 / 历史侧边栏）**：保留 `Ctrl+C` 原本的中断与退回 `cmd` 能力；一旦 `agy` 退出到 `cmd>`，自动感知并在该格子顶部显示可关闭的重进提示条，同时支持通过快捷键、右键菜单或历史侧边栏在原格子里一键接回原对话。

### 本版本范围

- 快捷键清空输入覆盖 `agy` 终端输入框、`Ctrl+Shift+I` 多行输入浮层（含图片附件草稿）及 `cmd` 命令行。
- 更改工作目录作用于当前选中的已有格子，复用 [dir-picker.ts](file:///mnt/d/project/superTer/frontend/src/dir-picker.ts) 的「打开过」与「新增」两种选目录模式；`Ctrl+Shift+O` 继续保留“选择目录新建格子”的行为。
- `agy` 退出感知与自动提示条仅作用于 `mode == "agy"` 的格子；干净 `cmd` 格子仅支持清空命令行与原地更改目录。
- 本版本保留默认 `Ctrl+C` 行为，不增加额外拦截弹窗。

### 反目标（出现即视为失败）

- 任何代码路径调用 `powershell.exe` 或 `pwsh.exe`（沿用项目零 PowerShell 约束，须通过 `scripts/check-no-powershell.sh`）。
- 触发清空输入快捷键时，在空输入框或回答生成期间误触发 `agy` 退出、误中断正在运行的回答或误打开回溯面板。
- 原地重启会话期间出现两个 `agy` 进程同时连接同一 `convId`，或原地替换会话时误发 `pane:exit` 导致格子从布局中消失。
- 重进对话或切换目录时被 `Terminate batch job (Y/N)?` 提示卡住，或把残留的 `Y` / 命令文本误注入仍在运行的对话中。
- 更改目录后，标题栏目录、Git 分支/worktree、文件路径跳转缓存或 `history.json` 中的目录仍停留在旧目录。

## 3. 约束

- 沿用 Go + Wails v2 + TypeScript + xterm.js + Windows ConPTY 架构，零 PowerShell。
- `agy` 本体运行在 WSL 发行版 `AgentDeck` 内，通过 `superTer` 管理的垫片 `%LOCALAPPDATA%\superTer\shim\agy.cmd`（[shim.go](file:///mnt/d/project/superTer/internal/shim/shim.go)）调用真实 `agy.cmd`，并自动注入 `--log-file`。
- Windows 侧进程树检查复用 [psguard/snapshot_windows.go](file:///mnt/d/project/superTer/internal/psguard/snapshot_windows.go) 的 Win32 Toolhelp 快照，无外部进程开销。
- 所有应用级快捷键继续统一使用 `Ctrl+Shift+*` 体系（[keys.ts](file:///mnt/d/project/superTer/frontend/src/keys.ts)），并确保弹窗打开时键盘输入不泄漏给背后终端。
- `state.json` 与 `history.json` 保持向后兼容。
- 仓库在 WSL 下交叉编译（`GOOS=windows`），纯逻辑在 Go 与 Vitest 单元测试覆盖；涉及真实 Windows ConPTY 与 `agy` 交互的行为须先完成第 5.5 节的前置实测并在 Windows 实机验收。

## 4. 方案选择

| 方案 | 特点 | 结论 |
|---|---|---|
| **方案 A：后端原地重启会话 + 轻量 `agy` 存活感知** | 在 `pane.Manager` 增加原地替换底层 ConPTY 会话的能力（保持同一 `pane.ID` 与布局槽位），第 2 条与第 3 条共用同一套干净重启流程；结合垫片状态标记与 `psguard` 进程树识别 `agy` 退出，提供自动提示条与历史栏智能重进；代价是需解耦 `pane.Manager` 的会话与格子生命周期，重启后旧滚屏由 `agy -r` 回放替代 | **用户选定** |
| 方案 B：保留原 ConPTY，直接向终端注入命令 | 改目录和重进直接往现有 `cmd.exe` 写入 `Ctrl+C`、`Y`、`cd /d` 与 `agy -r`；后端改动小且保留滚屏缓冲；面临 `Terminate batch job (Y/N)?` 状态不确定、命令粘连以及向运行中对话误写文本的风险 | 放弃 |
| 方案 C：布局槽位替换 + 手动入口（省略退出自动感知） | 复用“新建格子 + 关闭旧格子”并在前端替换布局槽位；无需改动 `shim` 与进程树存活检测；误按 `Ctrl+C` 退出后界面无自动提示，历史侧边栏也无法自动区分格子内 `agy` 是否已退出 | 放弃 |

选择理由：第 2、3 条都需要可靠地原地重启 `agy -r <convId>`，把“原地替换 ConPTY 会话”做成统一底层原语后，既彻底规避批处理 `Y/N` 卡死和双写风险，又能顺带闭环退出提示条与历史侧边栏联动体验。

## 5. 行为与设计细节

### 5.1 快捷键一键清空输入（`Ctrl+Shift+Backspace`）

1. **快捷键与作用域（[keys.ts](file:///mnt/d/project/superTer/frontend/src/keys.ts) / [main.ts](file:///mnt/d/project/superTer/frontend/src/main.ts)）**：
   - 新增动作 `'clearInput'`，绑定 `Ctrl+Shift+Backspace`（`e.ctrlKey && e.shiftKey && !e.altKey && !e.metaKey && e.code === 'Backspace'`）。
   - 弹窗互斥规则：
     - `dirPicker`、`snippetPalette`、`fileOpenSettings` 打开时忽略 `clearInput`，防止输入泄漏到背后终端。
     - `composer`（`Ctrl+Shift+I` 多行输入浮层）打开时，`clearInput` 放行并作用于 `composer` 自身（普通输入框如标题改名框、历史搜索框、目录搜索框仍保留原生编辑行为，不受影响）。
     - 无弹窗打开时，作用于当前焦点格子。
   - 额外鼠标入口（我方提议，供核对）：格子右键菜单新增「清空输入框 (`Ctrl+Shift+Backspace`)」，多行输入浮层底部按钮栏新增「清空」按钮。

2. **各输入场景行为**：
   - **多行输入浮层（[composer.ts](file:///mnt/d/project/superTer/frontend/src/composer.ts)）**：
     - 发送中（`this.sending === true`）忽略清空操作。
     - 否则递增草稿代次（防止在途异步图片粘贴回调在清空后回写附件），将 `textarea.value` 置空，释放所有已附加图片的 `previewUrl` 并清空附件列表，删除当前格子的 `drafts` 记录，焦点保持在输入框。
   - **干净 `cmd` 格子，或已退回到 `cmd>` 的 `agy` 格子**：
     - 向该格子写入 `\x1b`（`Esc`，Windows `cmd.exe` 命令行编辑器的标准整行清空键）。
   - **运行中的 `agy` 格子**：
     - 写入经第 5.5 节实测验证的纯编辑键序：先发送 48 组 `Ctrl+E` + `Ctrl+U` + `Backspace`（`\x05\x15\x7f`）自当前行向上清至首行，再发送 48 组 `Delete` + `Ctrl+E` + `Ctrl+U`（`\x1b[3~\x05\x15`）将光标下方各行拉上并逐行清空。
     - 该序列全程仅使用行编辑键，不发送 `Ctrl+C`、`Esc`、`Ctrl+D` 或 `Ctrl+K`：对单行、多行（含中文与粘贴块）、光标位于任意位置均一次清空；在空输入框或回答生成期间均零副作用（不退出、不中断生成、不开回溯面板、不误批子任务）。
     - 写入后调用 `v.recordKey(false)` 保持状态机回显抑制一致。

### 5.2 后端原地替换 ConPTY 会话（`internal/pane/manager.go`）

将“格子的存在周期（`pane.ID`、布局、历史映射）”与“底层一次 ConPTY 进程实例”解耦，作为第 2 条与第 3 条的共用核心能力：

1. **会话代次与防误销毁**：
   - 在 `pane` 结构中维护 `sessGen uint64`、`restarting bool`、`customName bool` 以及 `agyState`（见 5.4 节）。
   - 每次启动 ConPTY 生成新的 `myGen := p.sessGen`，其 `Read` 与 `Wait` 协程捕获 `myGen`：
     - `Wait` 协程在 `sess.Wait()` 返回后检查 `p.sessGen == myGen && !p.restarting`，仅当属于当前活跃代次且非原地重启时才执行 `p.closeOnce.Do(func() { m.finish(p) })`。
     - 原地重启关闭旧 `sess` 时，旧协程发现代次已过期，静默退出，不触发 `finish(p)`，也不向前端发 `pane:exit`。
   - `Write` / `Resize` 始终读取锁保护下的当前 `p.sess`；若处于 `restarting` 瞬间则返回温和错误或忽略，避免向已关闭句柄写入。
   - 若重启过程中用户同时点击关闭格子（`Close`），`Close` 标记 `closing` 并最终清理，避免状态竞态。

2. **统一原地重启步骤（`restart(id, targetDir, modeOverride, carryConv, force)`）**：
   - 按格子串行化（防止双击或快捷键连按并发重启同一格子；若该格子正在重启，直接返回提示错误）。
   - **收尾旧会话**：
     - 在关闭旧 `sess` 前触发一次日志尾读，捕获刚刚产生但尚未轮询到的 `convId`；若 `convId` 仍为空且 `mayHaveRunAgy(p)`，按既有 `HistoryJSONL` 兜底规则尝试补全一次 `convId`。
     - 递增 `p.sessGen` 并置 `p.restarting = true`。
     - 若旧 `agy` 仍在运行，先发送 `Ctrl+C` 两次并短等（不超过 `CtrlCWait`）让 `agy` 刷盘退出；随后关闭旧 `sess`，并执行 `KillInWSL(shim.LogPathWSL(m.d.LogDirWSL, p.info.ID))`，确保 WSL 侧无残留 `agy` 进程占用同一对话。
   - **计算新启动命令与元信息**：
     - 保留原 `p.info.ID`、`p.info.Color` 与 `p.createdAt`。
     - 名称规则（我方决定，供核对）：若用户手动改过名（`customName == true`）或未更改目录，保持原名称；若更改了目录且仍使用自动默认名（`customName == false`），按新目录重新生成 `naming.DefaultName(targetDir, otherPaneNames)`。
     - 启动命令：
       - `ModeAgy` 且 `carryConv && convId != ""`：`cmd.exe /k agy -r <convId>`（经第 5.5 节实测，`agy -r <convId>` 在新目录启动会直接采用新目录作为 `workspaceDirs` 并正常恢复原对话，无需额外 `--add-dir`）。
       - `ModeAgy` 且无 `convId`：`cmd.exe /k agy`。
       - `ModePlain`：`cmd.exe`。
   - **拉起新会话并同步状态**：
     - 用 `targetDir` 启动新的 ConPTY，更新 `p.sess`、`p.info.Dir`、`p.info.Name`、`p.agyState`（`agy` 模式重置为 `starting`，`plain` 模式保持 `none`），清除 `p.restarting`。
     - 复用原 `pane.ID` 的 `convlog.Follow` 协程（[tracker.go](file:///mnt/d/project/superTer/internal/convlog/tracker.go) 已通过 `sameHead` 与文件大小检测支持同一日志路径被新进程重写后自动从头跟踪）。
     - 若 `convId != ""`，立即 `History.Upsert` 写入更新后的 `Dir` 与 `Name`，保证历史分组与磁盘持久化即时同步。
     - 若新 ConPTY 启动失败：回滚退出该格子（调用 `finish(p)` 并返回错误给前端提示），避免留下无底层进程的僵尸格子。
   - **联动刷新与事件推送（[app.go](file:///mnt/d/project/superTer/app.go)）**：
     - 若目录发生变更：调用 `recordDir(targetDir)` 置顶记入 `RecentDirs` / `LastDir`；清理该格子的 `gitCache`（重置启动 `gitDir`、手动 worktree 锁定和 transcript 跟踪器）与 `pathCache`（`forgetPaths(id)`）；立即异步执行 `RefreshGit(id)`。
     - 推送新事件 `pane:restarted`（负载 `{ pane: pane.Info, reason: "dir" | "resume" }`），前端原地更新 `PaneView` 的标题栏、`term.reset()` 清屏、重置状态灯并收起退出提示条。

### 5.3 原地更改工作目录（带走当前对话）

1. **交互入口**：
   - **右键菜单**：新增「更改工作目录 (`Ctrl+Shift+G`)」。
   - **快捷键**：`Ctrl+Shift+G` 切换打开“更改当前格子工作目录”模式的目录选择器（无打开格子时弹出提示「没有打开的格子」）。
   - **点击标题栏目录路径**：[pane-view.ts](file:///mnt/d/project/superTer/frontend/src/pane-view.ts) 中 `.dir` 元素设为可点击（悬停微亮并提示「点击更改工作目录」）；`mousedown` 中阻止冒泡并调用 `suppressTitlebarDrag(this.bar, window)`（复用 worktree 分支按钮的防拖拽机制），`click` 触发更改该格子的目录。
2. **复用目录选择器（[dir-picker.ts](file:///mnt/d/project/superTer/frontend/src/dir-picker.ts)）**：
   - `DirPicker.show(mode, opts)` 支持传入目标场景：
     - 新建模式（`Ctrl+Shift+O`）：标题「选择目录」，主按钮「打开」，选中后新建 `agy` 格子（保持原样）。
     - 更改目录模式（`Ctrl+Shift+G` / 右键 / 点路径）：标题「更改工作目录」，主按钮「切换」，选中后对目标 `paneId` 调用 `api.changePaneDir(paneId, dir, cols, rows)`。
   - 若目标目录经 `state.NormalizeDirKey` 比较与当前格子目录一致：直接关闭弹窗并给出轻量 info 提示「当前已在该目录」，不重启进程。
   - 切换过程中若目标格子已关闭，忽略回调避免报错。
3. **新增 Wails 绑定（[app.go](file:///mnt/d/project/superTer/app.go)）**：
   - `ChangePaneDir(id, dir string, cols, rows int) (pane.Info, error)`：校验目录合法性（复用 `ValidateDir`）后执行原地重启（`carryConv = true`）。
4. **跨目录恢复对话行为（已实测确认）**：
   - 实测结果见第 5.5 节：`agy -r <convId>` 在目标目录启动后直接将 `workspaceDirs` 初始化为新目录并恢复原对话；因此直接用 `cmd.exe /k agy -r <convId>` 在新目录重启即可，后续 `Ctrl+Shift+R` 与关闭后从历史恢复均沿用更新后的 `Dir`，单一 `Dir` 字段即可保持完全一致。

### 5.4 `Ctrl+C` 退出感知与原地重进对话

1. **双信号 `agy` 存活感知（零 PowerShell）**：
   - **状态模型**：每个 `ModeAgy` 格子维护 `agyState`：`starting` -> `running` -> `exited`（重进或用户手动再敲 `agy` 后回到 `starting`/`running`）。
   - **信号一（垫片状态文件，正常退出零延迟）**：
     - 扩展 [shim.go](file:///mnt/d/project/superTer/internal/shim/shim.go) 的 `agy.cmd` 模板，通过纯 `cmd` 内置命令向 `%LOCALAPPDATA%\superTer\panes\%SUPERTER_PANE_ID%.state` 写入状态：
       ```bat
       @echo off
       setlocal DisableDelayedExpansion
       if defined SUPERTER_STATE_FILE >"%SUPERTER_STATE_FILE%" echo running
       call "<realAgy>" --log-file "<logDirWSL>/%SUPERTER_PANE_ID%.log" %*
       set "EC=%errorlevel%"
       if defined SUPERTER_STATE_FILE >"%SUPERTER_STATE_FILE%" echo exited
       exit /b %EC%
       ```
     - 格子退出时由 `finish(p)` 一并清理 `.state` 文件。
   - **信号二（`psguard` 进程树检测，兜底覆盖 `Terminate batch job (Y/N)?`）**：
     - 当 `Ctrl+C` 强行中断批处理脚本并弹出 `Terminate batch job (Y/N)?` 时，`agy.cmd` 后半段 `echo exited` 不会执行，但子进程树中的 `wsl.exe` 已经退出。
     - 复用 [app.go](file:///mnt/d/project/superTer/app.go) 的 `guard()` 巡检（将轮询间隔从 2 秒调整为 1 秒，保持轻量 Toolhelp 快照）：在同一次快照中既检查禁用 PowerShell，又检查每个 `ModeAgy` 格子根 PID 下是否存在 `wsl.exe` 后代进程（在 `internal/psguard` 新增纯函数 `HasDescendant(procs, roots, "wsl.exe")`）。
     - 状态转换防抖规则：
       - `starting -> running`：看到 `.state` 为 `running` 且观察到 `wsl.exe`，或持续见到 `wsl.exe` 进程。
       - `running -> exited`：读取到 `.state` 为 `exited`（立即判定），或连续 2 次快照未检测到 `wsl.exe`（约 1~2 秒内判定，规避短暂启动/切进程抖动）。
       - `starting -> exited`：若 `.state` 已明确变为 `exited`（`agy` 启动后秒退），直接判定 `exited`。
       - `exited -> running`：用户手动在 `cmd>` 敲 `agy` 后检测到 `wsl.exe` 重现或 `.state` 变为 `running`，自动恢复 `running` 并通知前端收起提示条。
   - 状态变化时推送新事件 `pane:agy-state`（`{ id: string, state: "running" | "exited" }`）。

2. **重进对话行为与防误触保护**：
   - 新增 Wails 绑定 `ResumePane(id string, cols, rows int, force bool) (pane.Info, error)`：
     - 仅允许 `ModeAgy` 格子调用（`plain` 格子返回友好提示）。
     - 执行前先做一次即时存活检测（读 `.state` + 一次 `psguard.Snapshot()`，解决刚按完 `Ctrl+C` 0.2 秒内立刻按 `Ctrl+Shift+R` 尚未来得及等到定时轮询的场景）。
     - 若即时检测发现 `agy` 仍在运行且 `force == false`（由快捷键 `Ctrl+Shift+R` 触发）：不中断当前对话，返回特定状态/提示「当前对话仍在运行中」。
     - 若已退出或 `force == true`（右键菜单主动触发「重新连接对话」）：调用 5.2 节原地重启流程（`carryConv = true`，有 `convId` 执行 `agy -r <convId>`，尚未产生 `convId` 则执行 `agy`）。
   - **历史侧边栏联动（`RestoreFromHistory`）**：
     - 当 `m.conv[rec.ConvID]` 指向一个已打开的格子 `id` 时，检查该格子的即时 `agy` 存活状态：
       - 若仍在运行：保持现有行为，返回 `FocusExisting: true`，前端聚焦并闪烁标题栏。
       - 若已退出：直接在该格子原地触发 `ResumePane(id, cols, rows, false)`，返回 `FocusExisting: true`（前端取消其他格子的放大态并聚焦该格子，格子内自动拉起 `agy -r <convId>`）。

3. **前端退出提示条与入口（[pane-view.ts](file:///mnt/d/project/superTer/frontend/src/pane-view.ts) / [main.ts](file:///mnt/d/project/superTer/frontend/src/main.ts)）**：
   - 在 `PaneView` 的 `.titlebar` 与 `.term` 之间增加紧凑提示条 `.exit-banner`（默认 `.hidden`）：
     - 文案：`对话已退出`（无 `convId` 时显示 `agy 已退出`）。
     - 操作按钮：「重新进入对话 (`Ctrl+Shift+R`)」与关闭按钮 `×`（关闭仅隐藏本轮提示，不影响快捷键和右键菜单）。
     - 显示或隐藏 `.exit-banner` 时，`.term` 容器高度自然自适应并触发 `ResizeObserver` 重新 `fit` 终端。
   - 右键菜单：对 `agy` 格子显示「重新进入对话 (`Ctrl+Shift+R`)」（`agy` 已退出时普通重进，仍在运行时点击可强制重连）。
   - 快捷键：`Ctrl+Shift+R` 作用于当前焦点 `agy` 格子（`force = false`）。

### 5.5 前置实测结论（已在本机 `Antigravity CLI 1.5.26` 实测验证）

1. **`agy` 输入框清空键序实测结论**：
   - `Ctrl+C`（1 次）：不清空输入内容，仅提示 `press ctrl+c again to exit`（连按 2 次直接退出 `agy`）。
   - `Ctrl+K`：绑定为 `Approve subagent fast`，存在误批风险，禁用。
   - `Ctrl+D`：空框时直接退出 `agy`，禁用。
   - `Ctrl+E` + `Ctrl+U`：清空当前整行（含光标后与中文字符）；`Backspace`（`\x7f`）向上合并空行，`Delete`（`\x1b[3~`）向下合并下一行。
   - **最终采用**：重复发送 `Ctrl+E` + `Ctrl+U` + `Backspace`（48 组）+ `Delete` + `Ctrl+E` + `Ctrl+U`（48 组）。实测 5 行中文光标位于第 3 行中间、8 行括号粘贴文本块均一次清空至空 `>` 提示符；空输入框发送该序列无任何输出、进程保持存活且不触发退出或弹窗。
2. **`agy -r <convId>` 跨目录启动实测结论**：
   - 在全新目录 `/tmp/agy-other-dir-*` 中执行 `agy -r <原属于 superTer 的 convId>`，日志确认：
     - `Creating CLI server backend: ... workspaceDirs=[/tmp/agy-other-dir-*]`
     - `Initializing CLI store manager for workspace /tmp/agy-other-dir-*`
     - `Resuming conversation <convId>` / `Streaming conversation <convId>`
   - 结论：直接在新目录启动 `cmd.exe /k agy -r <convId>` 即可把原对话完整带入新工作目录并同步切换工作区。

### 5.6 新增快捷键汇总

| 快捷键 | 功能 |
|---|---|
| `Ctrl+Shift+Backspace` | 清空当前对话输入框（终端输入框 / 多行输入浮层） |
| `Ctrl+Shift+G` | 更改当前格子工作目录（带走当前对话） |
| `Ctrl+Shift+R` | 退出后原地重新进入当前对话 |

## 6. 交给构建者决定

- 前端纯逻辑模块拆分方式（例如 `clear-input.ts`、`agy-state.ts` 及对应 Vitest 单元测试结构）。
- `pane:restarted`、`pane:agy-state` 事件字段命名细节与 TypeScript / Wails 绑定封装位置（[api.ts](file:///mnt/d/project/superTer/frontend/src/api.ts)）。
- 退出提示条 `.exit-banner` 与标题栏可点击路径 `.dir` 的具体深色主题配色、字号与悬停样式（沿用 [style.css](file:///mnt/d/project/superTer/frontend/src/style.css) 现有深色风格）。
- `guard()` 进程树巡检与 `.state` 文件检查的精确轮询周期与去抖计数（确保 1~2 秒内感知退出且无抖动）。
- 更改目录时，原地重启失败（如目录权限异常或 `conpty.Start` 失败）时的错误提示文案细节。
