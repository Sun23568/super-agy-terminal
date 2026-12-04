# superTer Worktree 分支自动跟踪与手动切换设计

日期：2026-12-04

## 1. 目的与背景

目前 `superTer` 标题栏的 Git 分支展示由 [app.go](file:///mnt/d/project/superTer/app.go) 与 [gitinfo.go](file:///mnt/d/project/superTer/internal/gitinfo/gitinfo.go) 实现：后端基于格子启动目录 `p.Dir` 向上查找 `.git` 并读取 `HEAD`，每 5 秒轮询一次本地目录（跳过 `\\` 开头的 WSL / UNC 目录），前端仅在切换焦点到其他格子时调用一次 `RefreshGit`。

日常在 `agy` 对话中常通过 `git worktree` 在隔离目录（如 `.worktrees/feat-xxx`）里切换分支开发，同时多个格子也会开在同一个主仓库下分别处理不同 worktree。当前机制始终读取格子启动目录对应的 `.git/HEAD`，导致对话进入 worktree 后标题栏仍停留在主仓库分支；此外，原地切分支也存在最长 5 秒的刷新延迟，WSL 路径目录停留在同一格子内更不会自动刷新。

本次按用户选定的方案一，在保持格子启动目录、历史分组与文件链接行为不变的前提下，让标题栏能够按格子自动跟踪对应 worktree 的分支，同时提供点击分支手动切换与更及时的分支刷新机制。

## 2. 目标、范围与反目标

### 目标
1. 同一个主仓库下同时打开多个 `agy` 格子时，每个格子独立跟踪自身对话所操作的 worktree，并在标题栏显示该 worktree 的分支名。
2. 当对话创建、进入或修改某个 linked worktree，或删除该 worktree / 回到主仓库继续提交与修改时，标题栏分支自动切换并保持稳定，避免偶发读取文件引起的分支抖动。
3. 标题栏分支徽章支持点击展开选择菜单，在“自动跟踪”、主目录及各 linked worktree 之间随时手动切换；`cmd` 格子同样可通过手动选择跟踪 worktree。
4. 补齐对话一轮结束（`running -> done` / `waiting`）、窗口重获焦点（`window focus`）与会话绑定（`pane:conv`）时的主动刷新，缩短原地切分支延迟，并覆盖 WSL / UNC 路径。
5. 消除 git 原子替换 `HEAD` 瞬间的分支闪断。

### 本版本范围
- 仅更新标题栏的分支显示与 tooltip 提示；格子的启动目录（`info.dir`）、历史记录（`history.json`）、终端文件路径解析（`ResolvePaths`）与分屏默认目录保持原样。
- 自动 worktree 跟踪作用于带有 `convId` 的 `agy` 格子；`cmd` 格子默认读取启动目录分支，支持点击标题栏分支手动绑定 worktree。
- 手动选择结果保存在运行时内存（随格子关闭释放），重启后重新按默认规则（`agy` 自动跟踪、`cmd` 启动目录）运行。
- 本版本不引入文件系统 watcher 依赖，先通过事件驱动刷新 + 现有 5 秒轮询 + 增量尾读 `transcript.jsonl` 实现。

### 反目标
- 任何路径调用 `powershell.exe` / `pwsh.exe`（保持零 PowerShell 约束，`scripts/check-no-powershell.sh` 通过）。
- 依赖外部 `git` 子进程读取分支或列出 worktree（保持纯文件读取）。
- 多个格子开在同一个主仓库下时发生分支串格（A 格子的 worktree 分支污染 B 格子）。
- 仓库不存在 linked worktree 时，在轮询中读取 `\\wsl.localhost\` 下的 `transcript.jsonl` 造成多余跨系统 I/O。
- 下拉菜单打开期间拖动标题栏或向背后终端泄漏键盘输入。

## 3. 约束

- 沿用 Go + Wails v2 + TypeScript + xterm.js 架构，零 PowerShell、零外部 `git` 进程调用。
- `agy` 对话日志路径位于 `\\wsl.localhost\AgentDeck\home\agentdeck\.gemini\antigravity-cli\brain\<convId>\.system_generated\logs\transcript.jsonl`（与 [app.go](file:///mnt/d/project/superTer/app.go) 中 `historyJSONL` 同源）。
- 所有磁盘与 WSL 路径读取继续包裹在超时保护内（默认 `gitReadTimeout = 500ms`），超时直接放弃本次更新并保留上次有效显示。
- 保持 `pane:git` 事件向后兼容：保留 `id` 与 `branch` 字段，新增可选元数据字段供前端展示 tooltip 与工作区状态。
- 核心解析与判定逻辑（worktree 发现、路径归一化、`transcript.jsonl` 信号提取与切换状态机）全部实现为可单元测试的纯函数或无 UI 依赖模块。

## 4. 方案选择

| 方案 | 特点 | 结论 |
|---|---|---|
| **方案一：自动跟踪 `transcript.jsonl` + 仅更新标题栏分支 + 点击分支手动切换** | 每个 `agy` 格子按自身 `convId` 增量尾读 `transcript.jsonl`，匹配主仓库 `.git/worktrees/` 后展示对应 `HEAD`；标题栏保留点击手动切换兜底；启动目录、历史分组与文件链接保持不变 | **用户选定** |
| 方案二：方案一 + 同步切换格子活跃目录（`activeDir`） | 同步改变标题栏目录展示与终端相对路径点击解析基目录；需要处理相对路径回退、路径缓存失效与分屏目录联动，改动面与边界复杂度明显更大 | 放弃 |
| 方案三：纯手动切换（点击标题栏分支选择 worktree） | 零日志解析，实现最简；每次进入 worktree 均需手动点击切换，缺少自动显示体验 | 放弃 |

选择理由：方案一直接解决多格子同仓库下 worktree 分支自动显示的问题，改动集中在 Git 状态模块与标题栏，对历史记录、目录分组与文件链接零侵入，同时用手动切换覆盖 `cmd` 格子与人工纠偏场景。

## 5. 行为与设计细节

### 5.1 仓库与 Worktree 发现（`internal/gitinfo`）

在 [gitinfo.go](file:///mnt/d/project/superTer/internal/gitinfo/gitinfo.go) 中扩展对公共 `.git` 目录与全部 worktree 的纯文件读取能力：

```go
type Worktree struct {
	Path   string // 工作目录路径（Windows 侧规范化路径，供展示与比较）
	GitDir string // 该 worktree 对应的 git 管理目录（含 HEAD 文件）
	Branch string // 当前分支名或 7 位短 SHA；读取失败时为空
	IsMain bool   // true 表示主工作树，false 表示 linked worktree
}
```

1. **解析公共管理目录（`CommonGitDir(gitDir string) string`）**：
   - 若 `<gitDir>/commondir` 存在（表明 `gitDir` 为 linked worktree 的管理目录，如 `.git/worktrees/feat-x`），读取其首行相对/绝对路径并经 `resolveGitDir` 解析得到主 `.git` 目录（`commonDir`）。
   - 若 `<gitDir>/commondir` 不存在，`commonDir = gitDir`。
2. **解析主工作树路径**：
   - 当 `commonDir` 的末尾目录名为 `.git`（大小写不敏感）时，主工作树路径为 `filepath.Dir(commonDir)`。
   - 裸仓库（无主工作树）场景下仅枚举 linked worktree。
3. **枚举 linked worktrees（`ListWorktrees(dir string) (startupGitDir string, items []Worktree, err error)`）**：
   - 先用 `FindGitDir(dir)` 找到启动目录的 `startupGitDir`，再求 `commonDir`。
   - 收集主工作树（若存在且目录存在）作为列表首项（`IsMain: true`）。
   - 读取 `<commonDir>/worktrees` 下的每个子目录 `<name>`：
     - 读取 `<commonDir>/worktrees/<name>/gitdir` 首行（内容通常指向 `<worktreeRoot>/.git`，可能为 `/mnt/d/...`、`D:\...`、`\\wsl.localhost\...` 或相对路径）。
     - 复用 `resolveGitDir` 转为当前 OS 可访问路径，去掉末尾 `.git` 得到 `wtPath`。
     - 校验 `wtPath` 目录存在且 `<commonDir>/worktrees/<name>/HEAD` 可读；失效/残留的 worktree 条目自动忽略。
     - 调用 `Branch(wtGitDir)` 读取当前分支名（或 7 位短 SHA）。
   - linked worktree 按目录路径排序输出，保证列表顺序稳定。
4. **路径规范化与跨格式匹配**：
   - 每个 `Worktree` 计算规范化匹配键：同时支持 Windows 路径（如 `D:\project\superTer\.worktrees\feat-x`）、WSL 盘符路径（`/mnt/d/project/superTer/.worktrees/feat-x`）以及相对主工作树路径（`.worktrees/feat-x`），统一转换为小写正斜杠格式用于前缀与目录边界匹配（匹配时要求路径结束或紧跟 `/` / `\` / 引号 / 空白，防止 `feat-x` 误匹配 `feat-x2`）。

### 5.2 对话 Worktree 自动跟踪（`internal/gitinfo` 或 `internal/convlog`）

为每个 `agy` 格子提供增量式 `transcript.jsonl` 解析器（独立结构 `TranscriptTracker`，纯逻辑可单测）：

1. **按需触发与零额外开销**：
   - 只有满足以下全部条件时才读取 `transcript.jsonl`：
     - 格子处于 `auto` 模式；
     - 格子已有非空 `convId`；
     - 该格子所属仓库在 `<commonDir>/worktrees` 下存在至少一个有效 linked worktree。
   - 仓库没有 linked worktree 时直接跳过 `transcript.jsonl` 读取，直接读取启动目录 `HEAD`。
2. **增量尾读与截断/切换会话处理**：
   - 每个格子记录 `(convID, offset, headFingerprint, partialLine, detectedWorktreeGitDir)`。
   - `convId` 发生变化（新会话、恢复会话或切换会话）时，重置偏移量与已检测 worktree。
   - 首次读取已有较长的 `transcript.jsonl` 时，若文件大于 `2 MiB`，从 `size - 2 MiB` 处跳到下一行起点开始扫描（兼顾恢复历史会话时找回当前 worktree 与读取耗时可控）；后续刷新只从 `offset` 读取新增字节；若检测到文件截断或头部指纹变化则从头重扫。
   - 每次读取整体受 `gitReadTimeout` 约束。
3. **工具调用提取与切换状态机**：
   - 解析每一行 JSON 的 `tool_calls` 数组（字段 `name` 与 `args map[string]string`；`args` 中的字符串值先尝试 `json.Unmarshal` 还原转义，还原失败时保留原文）。
   - 提取每个工具调用的信号强度与目标 worktree：
     - **强进入信号（切换到某个 linked worktree）**：
       - `write_file` / `edit_file`：检查 `Path` 是否落入某个已知 linked worktree 目录内。
       - `run_command`：检查 `CommandLine`：
         - 若命令属于删除/清理该 worktree（匹配 `git worktree remove`、`git worktree prune`、`rm -rf` 指向该路径），视作退出/清理信号，触发回退而非进入。
         - 其余命令若明确引用了某个 linked worktree 路径（完整 WSL/Windows 路径或相对主仓库路径如 `.worktrees/feat-x`）：当命令中仅命中唯一一个 linked worktree 时，切换为该 worktree；若命令同时出现多个 linked worktree，优先提取 `git worktree add`、`cd`、`git -C` 紧跟的目标路径，仍无法唯一确定时忽略该条命令。
     - **强返回信号（回到启动目录 / 主工作树）**：
       - 当前处于某个 linked worktree 时，若出现以下任一情况，清除 `detectedWorktreeGitDir` 回到格子启动目录对应的分支：
         - `write_file` / `edit_file` 修改了主工作树内（且位于所有 linked worktree 之外）的文件；
         - `run_command` 执行 `git worktree remove` 移除了当前跟踪的 worktree；
         - `run_command` 在未引用任何 linked worktree 的前提下，对主仓库执行了分支或提交变更命令（`git checkout`、`git switch`、`git merge`、`git rebase`、`git commit`、`git reset`）。
     - **弱信号（保持稳定、不抖动）**：
       - `read_file` 以及未提及任何 worktree 路径的只读命令（如 `git status`、`ls`）保持当前已选 worktree 不变，防止在 worktree 开发期间查阅主仓库文档或运行辅助查询导致标题栏分支反复跳动。
   - **worktree 消失自动回落**：
     - 每次刷新时若 `detectedWorktreeGitDir`（或手动绑定的 `pinnedGitDir`）对应的 worktree 已不在有效列表中或 `HEAD` 不再可读，自动清除绑定并回落到格子启动目录的分支。

### 5.3 后端状态管理、刷新策略与 Wails 绑定（`app.go`）

1. **缓存与状态结构扩展**：
   扩展 `gitCacheEntry` 记录：
   - `dir`：格子启动目录
   - `startupGitDir`：启动目录解析出的 `gitDir`
   - `mode`：`"auto"`（默认）或 `"manual"`
   - `pinnedGitDir`：手动模式下绑定的 `gitDir`
   - `tracker`：`transcript.jsonl` 增量状态（含 `convID`、`offset`、`detectedGitDir`）
   - `lastBranch`、`lastWorktreePath`、`lastIsWorktree`、`lastManual`、`lastHasWorktrees`：用于精确去重，只在展示信息变化时推送事件。
2. **`pane:git` 事件负载扩展（向后兼容）**：
   ```json
   {
     "id": "p123...",
     "branch": "feat/clipboard-image-paste",
     "worktree": "D:\\project\\superTer\\.worktrees\\feat-clipboard-image-paste",
     "isWorktree": true,
     "manual": false,
     "hasWorktrees": true
   }
   ```
   - `worktree`：当前跟踪的工作树路径（主工作树或 linked worktree；非 Git 仓库为空）。
   - `isWorktree`：当前显示的分支是否来自区别于格子启动目录的 worktree（或者来自 linked worktree；具体判定：当前生效的 `activeGitDir != startupGitDir`，即“当前显示的分支已脱离启动目录的默认分支”）。
   - `manual`：是否处于手动锁定模式。
   - `hasWorktrees`：该仓库当前是否至少存在一个 linked worktree（用于前端提示可点击切换）。
3. **新增 Wails 绑定**：
   - `ListGitWorktrees(paneID string) (GitWorktreeList, error)`：
     - 返回 `{ Mode: "auto"|"manual", ActiveGitDir: string, StartupGitDir: string, CanAuto: bool, Items: []GitWorktreeItem }`。
     - `CanAuto` 对 `agy` 格子为 `true`，对 `plain` 格子为 `false`。
     - 每次调用实时扫描 worktree 列表与各分支名（受 `gitReadTimeout` 保护）。
   - `SelectGitWorktree(paneID string, gitDir string) error`：
     - `gitDir == ""`：切回 `auto` 模式（对 `agy` 格子重新按 transcript 检测；对 `plain` 格子回到启动目录）并立即刷新推送 `pane:git`。
     - `gitDir != ""`：校验该 `gitDir` 属于当前格子所在仓库的有效 worktree 后，设为 `manual` 模式并绑定 `pinnedGitDir = gitDir`，立即刷新推送 `pane:git`。
4. **刷新时机与防闪断**：
   - **保留现有 5 秒轮询**（`pollGitOnce`，继续跳过 `\\` 启动目录避免闲置网络盘卡顿）。
   - **新增主动刷新触发点**：
     - 后端 `emitter.Conv(id, convID)` 收到新会话 ID 时，异步触发 `RefreshGit(id)`（让新会话或恢复会话第一时间识别 worktree）。
     - 前端 `tickStatus()` 中任一格子状态从 `running` 变为 `done` 或 `waiting` 时，调用 `api.refreshGit(v.id)`（每次对话或命令执行完毕立即刷新，同时覆盖本地与 WSL 路径）。
     - 前端 `window` `focus` 事件触发时，对当前焦点格子调用 `api.refreshGit(focused)`（从外部终端/IDE 切回 superTer 时立刻同步）。
     - 既有 `focusPane(id)` 保持不变。
   - **防 `HEAD` 原子替换闪断**：
     - 当 `readBranch(gd)` 首次失败但 `gd` 目录依然存在（`os.Stat(gd)` 成功）时，短暂等待 30ms 后重试一次；若仍失败则保留上次缓存的 `branch`，跳过本次事件推送，避免在 git 替换 `HEAD.lock -> HEAD` 瞬间把标题栏分支闪烁清空。

### 5.4 前端标题栏展示与切换菜单（`frontend/src`）

1. **标题栏分支徽章（[pane-view.ts](file:///mnt/d/project/superTer/frontend/src/pane-view.ts) / [style.css](file:///mnt/d/project/superTer/frontend/src/style.css)）**：
   - 分支文本格式：保持简洁的 `⎇ <branch>`；当 `isWorktree` 为 `true` 时添加 `.worktree` 样式类（如轻微高亮底色或边框，一目了然当前在隔离 worktree 中）；当 `manual` 为 `true` 时附加轻提示或样式区分。
   - Tooltip（`title`）展示完整上下文：
     - 普通主目录：`分支：<branch>\n目录：<worktree>`（存在 worktree 时补充“点击切换 worktree”）。
     - 跟踪 worktree：`分支：<branch>\nWorktree：<worktree>\n模式：自动跟踪 / 手动锁定（点击切换）`。
2. **点击分支弹出 worktree 选择菜单**：
   - 当仓库存在 worktree（或处于手动模式）时，分支徽章显示 `cursor: pointer`，悬停轻微提亮。
   - 在 `branchEl` 的 `mousedown` 中 `stopPropagation()` 防止触发拖拽；`click` 时调用 `api.listGitWorktrees(paneId)`，在分支徽章正下方弹出轻量深色浮层菜单（贴近现有右键菜单 `.menu` 风格，自动做窗口右/下边界防溢出）。
   - 菜单内容：
     - `agy` 格子顶部显示：`自动跟踪`（当前为 `auto` 模式时带勾选标记 `✓`）。
     - 分隔线。
     - 仓库工作树列表：主目录标记“主目录”，其余显示 worktree 目录名；每项右侧显示对应分支名，悬浮显示完整路径；当前生效项高亮/勾选。
   - 交互细节：
     - 点击某一项调用 `api.selectGitWorktree(paneId, gitDir)` 并关闭菜单，焦点回到终端。
     - 点击菜单外部或按 `Esc` 关闭菜单；打开菜单时保持与右键菜单互斥（打开其中一个会先关闭另一个）。
     - 若点击时后端返回空列表或失败，给出轻量 toast 提示并同步刷新分支。
3. **前端纯函数模型与测试**：
   - 抽离纯函数模块（如 `frontend/src/git-branch.ts`）处理 `pane:git` 状态格式化（显示文本、tooltip、样式状态）及 worktree 菜单项排序/展示数据，配 Vitest 单元测试。

## 6. 交给构建者决定

- `TranscriptTracker` 放在 `internal/gitinfo` 还是独立子包，以及具体正则表达式与路径 token 提取实现细节（需配覆盖 WSL 路径、Windows 路径、相对路径、`git worktree add/remove`、读文件防抖动的完整单元测试）。
- `brainRoot` 的可注入方式（便于在 `app_test.go` 中用 `t.TempDir()` 端到端测试 `transcript.jsonl` 增量跟踪与 worktree 切换）。
- 分支徽章 `.worktree` / `.manual` 的具体深色主题配色与下拉菜单像素间距（沿用 `style.css` 现有深色风格）。
- `window focus` 刷新仅刷当前焦点格还是同时刷所有非 UNC 格子（至少确保焦点格立即刷新）。
