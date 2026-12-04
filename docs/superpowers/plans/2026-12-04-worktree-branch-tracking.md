# Worktree Branch Tracking Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 superTer 标题栏能够按格子自动跟踪 `agy` 对话正在操作的 `git worktree` 分支，同时支持点击分支徽章手动切换 worktree，并补齐对话结束与窗口聚焦时的即时刷新和防闪断保护。

**Architecture:** 后端在 `internal/gitinfo` 扩展纯文件 worktree 发现（`worktree.go`）与增量式 `transcript.jsonl` worktree 识别器（`transcript.go`）；`app.go` 为每个格子维护独立自动/手动跟踪状态、按需读取 transcript、增加 `HEAD` 临时读失败重试与 `ListGitWorktrees` / `SelectGitWorktree` 绑定并扩展 `pane:git` 负载；前端抽离纯函数模块 `git-branch.ts` 处理分支展示与菜单模型，在 `pane-view.ts` 与 `main.ts` 接入可点击分支徽章下拉菜单及状态流转/窗口聚焦自动刷新。

**Tech Stack:** Go 1.24 + Wails v2；TypeScript 5.9 + Vite 7 + Vitest 5 + xterm.js 6。

**Spec:** [docs/superpowers/specs/2026-12-04-worktree-branch-tracking-design.md](file:///mnt/d/project/superTer/docs/superpowers/specs/2026-12-04-worktree-branch-tracking-design.md)

## Global Constraints

- 零 PowerShell：`bash scripts/check-no-powershell.sh` 退出码为 `0`；分支与 worktree 读取全程基于 Go 标准库文件 I/O，零外部 `git` 子进程调用。
- 向后兼容：`pane:git` 保留 `id` 与 `branch` 字段并追加可选元数据；格子启动目录 `info.dir`、`history.json`、终端路径点击 `ResolvePaths` 与分屏默认目录保持原样。
- 超时保护：磁盘与 `\\wsl.localhost\` 读取统一包裹在 `gitReadTimeout`（默认 `500ms`）内；仓库没有 linked worktree 时跳过 `transcript.jsonl` 读取。
- 手动选择仅保存在运行时内存，随格子关闭释放，重启恢复默认规则（`agy` 自动跟踪、`cmd` 启动目录）。
- 所有 Go 测试命令前缀：`export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH"`。

## Review Focus

1. **同名目录前缀误匹配**：仓库同时存在 `.worktrees/feat` 与 `.worktrees/feat-2` 时，指向 `.worktrees/feat-2/app.go` 的路径或命令精确匹配 `feat-2`（由 Task 1 与 Task 2 测试固定）。
2. **多格子同主仓库并发隔离与按需读日志**：两个 `agy` 格子开在同一主仓库下各自操作不同 worktree 时独立展示对应分支、互不串格；无 linked worktree 的仓库跳过 `transcript.jsonl` 读取（由 Task 3 测试固定）。
3. **超大 `transcript.jsonl` 首次截断读取与重写重扫**：首次扫描超过 `2 MiB` 的日志时从尾部 `2 MiB` 跳至下一行起点开始解析；日志被截断或头部变化时从头重扫（由 Task 2 测试固定）。
4. **git 原子替换 `HEAD` 瞬间防闪断**：`readBranch` 临时失败且 `gitDir` 仍存在时短暂重试一次并保留上次分支显示，仅在 `.git` 真正消失后发出清空事件（由 Task 3 测试固定）。
5. **从 linked worktree 目录直接启动格子**：格子启动目录本身是 linked worktree（`.git` 为文件且管理目录含 `commondir`）时，默认跟踪启动 worktree，且 `ListGitWorktrees` 同时返回主目录与兄弟 worktree（由 Task 1 与 Task 3 测试固定）。

---

### Task 1: 公共 `.git` 解析、Worktree 枚举与跨格式路径匹配（Go `internal/gitinfo`）

**Files:**
- Create: `internal/gitinfo/worktree.go`
- Create: `internal/gitinfo/worktree_test.go`

**Interfaces:**
- Consumes: `FindGitDir(dir string) (string, error)`, `Branch(gitDir string) (string, error)`, `resolveGitDir(baseDir, target string) string`, `resolveGitDirForOS(goos, baseDir, target string) string`（均位于 `internal/gitinfo/gitinfo.go`）
- Produces:
  - `type Worktree struct { Path string; GitDir string; Branch string; IsMain bool }`
  - `func CommonGitDir(gitDir string) string`
  - `func ListWorktrees(dir string) (startupGitDir string, items []Worktree, err error)`
  - `func NormalizeMatchKey(p string) string`
  - `func SameGitDir(a, b string) bool`
  - `func MatchWorktreePath(rawPath, mainRoot string, worktrees []Worktree) (gitDir string, isMain bool, ok bool)`

- [ ] **Step 1: Write failing tests in `internal/gitinfo/worktree_test.go`**

覆盖以下测试用例：
1. `TestCommonGitDirAndListWorktrees_MainAndLinked`：
   - 临时目录创建主仓库 `repo/.git`（`HEAD = ref: refs/heads/main`）与两个 linked worktree（`repo/.worktrees/feat` 分支 `feat/a`、`repo/.worktrees/feat-2` 分支 `feat/b`），各含 `commondir`（`../..`）、`gitdir`（指向工作树 `.git`）和 `HEAD`，外加一个残留失效条目 `worktrees/stale`（工作树目录不存在）。
   - 从主仓库子目录调用 `ListWorktrees(subDir)`：断言 `startupGitDir == repo/.git`、`len(items) == 3`、首项 `IsMain == true && Branch == "main"`、后两项按路径有序且过滤掉 `stale`。
   - 从 linked worktree 目录调用 `ListWorktrees(wtFeat)`：断言 `startupGitDir == repo/.git/worktrees/feat`、`CommonGitDir(startupGitDir) == repo/.git`，且 `items` 仍包含主目录与两个 linked worktree。
2. `TestNormalizeMatchKeyAndMatchWorktreePath`：
   - 断言 `NormalizeMatchKey` 将 `D:\project\superTer\.worktrees\feat` 与 `/mnt/d/project/superTer/.worktrees/feat/` 归一化为同一键，将 `\\wsl.localhost\AgentDeck\home\u\repo` 与 `/home/u/repo` 归一化为同一键。
   - 存在 `feat` 与 `feat-2` 两个 worktree 时，断言：
     - `MatchWorktreePath("/mnt/d/project/superTer/.worktrees/feat-2/app.go", mainRoot, wts)` 命中 `feat-2`（`isMain == false`）；
     - `MatchWorktreePath(".worktrees/feat/app.go", mainRoot, wts)` 命中 `feat`；
     - `MatchWorktreePath("D:\\project\\superTer\\app.go", mainRoot, wts)` 命中主仓库（`isMain == true`）；
     - `MatchWorktreePath("/tmp/other/file.go", mainRoot, wts)` 返回 `ok == false`。

- [ ] **Step 2: Run tests to verify they fail**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./internal/gitinfo -run "TestCommonGitDir|TestNormalizeMatchKey" -v`
Expected: FAIL with undefined symbols (`CommonGitDir`, `ListWorktrees`, `NormalizeMatchKey`, `MatchWorktreePath`).

- [ ] **Step 3: Implement `internal/gitinfo/worktree.go`**

实现接口：
- `CommonGitDir(gitDir string) string`：读取 `<gitDir>/commondir` 首行，存在且非空时经 `resolveGitDir(gitDir, line)` 返回，否则返回 `filepath.Clean(gitDir)`。
- `ListWorktrees(dir string) (string, []Worktree, error)`：
  - `FindGitDir(dir)` 得 `startupGitDir`，`CommonGitDir(startupGitDir)` 得 `commonDir`。
  - 当 `strings.EqualFold(filepath.Base(commonDir), ".git")` 且 `filepath.Dir(commonDir)` 为存在目录时，将主工作树加入首项（`IsMain: true`，`Branch` 读自 `commonDir`）。
  - 扫描 `<commonDir>/worktrees`：对每个子目录读 `gitdir` 首行、经 `resolveGitDir(wtGitDir, line)` 解析并剥离末尾 `.git` 段得 `wtPath`；`os.Stat(wtPath)` 确认为目录且 `Branch(wtGitDir)` 成功时加入候选列表；linked worktree 按 `NormalizeMatchKey(Path)` 升序排列。
- `NormalizeMatchKey(p string) string`：去引号与空白、统一 `/`、将 `D:/...` 与 `/mnt/d/...` 统一映射到 `drive:d/...`、将 `//wsl.localhost/<distro>/...` 或 `//wsl$/<distro>/...` 剥离前缀映射到 `/...`，全小写并去尾部 `/`。
- `SameGitDir(a, b string) bool`：比较非空的 `NormalizeMatchKey(a) == NormalizeMatchKey(b)`。
- `MatchWorktreePath(rawPath, mainRoot string, worktrees []Worktree) (string, bool, bool)`：
  - 清洗 `rawPath`，若是相对路径且 `mainRoot != ""` 则拼在 `mainRoot` 下。
  - 按 `NormalizeMatchKey(wt.Path)` 长度降序匹配（确保嵌套在主仓库下的 `.worktrees/feat-2` 优先于 `.worktrees/feat` 与主仓库）；目录边界判定要求完全相等或 `key[len(wtKey)] == '/'`。

- [ ] **Step 4: Run tests to verify they pass**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./internal/gitinfo -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/gitinfo/worktree.go internal/gitinfo/worktree_test.go
git commit -m "feat(gitinfo): add worktree discovery and cross-format path matching"
```

---

### Task 2: 增量式 `transcript.jsonl` Worktree 跟踪器（Go `internal/gitinfo`）

**Files:**
- Create: `internal/gitinfo/transcript.go`
- Create: `internal/gitinfo/transcript_test.go`

**Interfaces:**
- Consumes: `Worktree`, `MatchWorktreePath`, `SameGitDir`（Task 1）
- Produces:
  - `const MaxInitialTranscriptScan int64 = 2 * 1024 * 1024`
  - `type TranscriptState struct { ConvID string; Offset int64; Head []byte; Partial []byte; DetectedGitDir string }`
  - `func AnalyzeTranscriptLine(line []byte, mainRoot string, worktrees []Worktree, currentGitDir string) (nextGitDir string, changed bool)`
  - `func UpdateTranscriptWorktree(st *TranscriptState, convID, transcriptPath, mainRoot string, worktrees []Worktree) (string, error)`

- [ ] **Step 1: Write failing tests in `internal/gitinfo/transcript_test.go`**

覆盖以下测试用例：
1. `TestAnalyzeTranscriptLine_ToolCallSignals`：
   - 构造带主仓库与两个 worktree（`.worktrees/feat`、`.worktrees/feat-2`）的测试集。
   - `edit_file` / `write_file` 指向 `feat-2`（含 `args` 中双重 JSON 引号编码如 `"\"/mnt/d/repo/.worktrees/feat-2/app.go\""`）-> 切换至 `feat-2`。
   - `run_command` 执行 `git worktree add .worktrees/feat -b feat/a`、`cd .worktrees/feat && go test ./...`、`git -C D:\repo\.worktrees\feat status` -> 切换至 `feat`。
   - `read_file` 读取主仓库文件或 `run_command` 执行 `git status` -> 保持 `feat` 不变（防抖）。
   - `run_command` 同时列出 `feat` 与 `feat-2` 且无 `cd`/`git -C`/`worktree add` 目标 -> 保持不变。
   - `run_command` 执行 `git worktree remove .worktrees/feat` 或 `rm -rf .worktrees/feat` -> 清空 `nextGitDir` 回落主仓库。
   - `write_file` 修改主仓库文件，或无 worktree 路径的 `run_command` 执行 `git merge feat/a` / `git checkout main` / `git commit -m "x"` -> 清空 `nextGitDir` 回落主仓库。
2. `TestUpdateTranscriptWorktree_IncrementalTruncateConvSwitchAndTailCap`：
   - 增量追加写入两轮工具调用，断言第二次只读新增字节并正确切换 `DetectedGitDir`。
   - 模拟文件被截断重写（新头部指纹），断言从头重扫并更新为新 worktree。
   - 切换 `convID` 时重置 `Offset` 与 `DetectedGitDir`。
   - 构造超过 `MaxInitialTranscriptScan`（> 2 MiB，前缀填充大量无关行，尾部 1 KB 包含 `edit_file` 命中 `feat`）的文件，断言首次读取只扫描尾部 2 MiB、跳过残缺首行并准确检出 `feat`。

- [ ] **Step 2: Run tests to verify they fail**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./internal/gitinfo -run "TestAnalyzeTranscriptLine|TestUpdateTranscriptWorktree" -v`
Expected: FAIL with undefined symbols.

- [ ] **Step 3: Implement `internal/gitinfo/transcript.go`**

关键实现要点：
- 定义 `transcriptRecord`（仅解析 `tool_calls []struct { Name string; Args map[string]string }`），辅助函数 `decodeArg(raw string) string` 先尝试 `json.Unmarshal([]byte(raw), &s)`，失败则返回 `raw`。
- `AnalyzeTranscriptLine` 顺序遍历每条 `tool_calls`：
  - `write_file` / `edit_file`：取 `Path`，调 `MatchWorktreePath`；命中 linked worktree 则设为该 `gitDir`，命中主工作树则清空为 `""`。
  - `run_command`：取 `CommandLine`：
    - 若包含 `git worktree remove` / `git worktree prune` 或 `rm -rf` 指向当前 `currentGitDir`（或任一 linked worktree 的删除目标），清回 `""`（匹配当前跟踪 worktree 或通用 prune 时清空）。
    - 提取路径候选：优先解析 `git worktree add <path>`、`cd <path>`、`git -C <path>` 紧跟的 token；否则对命令按空白/引号/常见分隔符（`&&`、`;`、`|`）切分并匹配所有 linked worktree。命中唯一 linked worktree 则切换；命中多个则忽略。
    - 若未命中任何 linked worktree，且命令包含主仓库变更动词（`git checkout`、`git switch`、`git merge`、`git rebase`、`git commit`、`git reset`）则清回 `""`。
  - `read_file` 与其他工具：保持 `currentGitDir` 不变。
- `UpdateTranscriptWorktree`：
  - `st.ConvID != convID` 时重置 `st`。
  - 打开 `transcriptPath` 并 `Stat`：文件不存在直接返回 `st.DetectedGitDir, nil`。
  - 若 `st.Offset == 0 && len(st.Head) == 0 && size > MaxInitialTranscriptScan`：seek 到 `size - MaxInitialTranscriptScan`，读取并丢弃首个 `\n` 之前的残缺行，记录当前 `Head`（前 128 字节指纹）与新 `Offset`。
  - 若 `size < st.Offset` 或前 128 字节与 `st.Head` 不同：重置 `Offset = 0`, `Head = nil`, `Partial = nil`, `DetectedGitDir = ""` 后重扫。
  - 按 `\n` 切行，把未闭合尾行留在 `st.Partial`，每条完整行调用 `AnalyzeTranscriptLine`。

- [ ] **Step 4: Run tests to verify they pass**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./internal/gitinfo -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/gitinfo/transcript.go internal/gitinfo/transcript_test.go
git commit -m "feat(gitinfo): add incremental transcript worktree tracker"
```

---

### Task 3: 后端 Worktree 跟踪、防闪断重试、`pane:git` 负载与 Wails 绑定（`app.go`）

**Files:**
- Modify: `app.go:25-108,505-646`
- Modify: `app_test.go`

**Interfaces:**
- Consumes: Task 1 与 Task 2 在 `internal/gitinfo` 提供的全部导出类型与函数；`pane.Manager.List()`（已含 `ID`, `Dir`, `ConvID`, `Mode`）
- Produces:
  - `type GitWorktreeItem struct { Path string \`json:"path"\`; GitDir string \`json:"gitDir"\`; Branch string \`json:"branch"\`; IsMain bool \`json:"isMain"\`; IsStartup bool \`json:"isStartup"\`; Active bool \`json:"active"\` }`
  - `type GitWorktreeList struct { Mode string \`json:"mode"\`; ActiveGitDir string \`json:"activeGitDir"\`; StartupGitDir string \`json:"startupGitDir"\`; CanAuto bool \`json:"canAuto"\`; Items []GitWorktreeItem \`json:"items"\` }`
  - `func (a *App) ListGitWorktrees(paneID string) (GitWorktreeList, error)`
  - `func (a *App) SelectGitWorktree(paneID string, gitDir string) error`
  - `pane:git` 事件负载（`map[string]any`）：`id`、`branch`、`worktree`、`isWorktree`、`manual`、`hasWorktrees`
  - `emitter.Conv(id, convID)` 异步触发 `go a.RefreshGit(id)`

- [ ] **Step 1: Write failing tests in `app_test.go`**

先兼容现有 `app_test.go` 中对 `pane:git` 事件负载的读取辅助函数（统一支持 `map[string]any` 读取 `id`/`branch`/元数据），再新增以下测试：
1. `TestRefreshGit_TracksPerPaneWorktreeWithoutCrossTalkAndSkipsTranscriptWithoutWorktrees`：
   - 构造主仓库 `repo`（无 worktree）与一个 `agy` 格子，指定 `brainRoot` 中写入 `transcript.jsonl`，断言刷新后 `branch == "main"` 且 `transcript.jsonl` 读取次数为 `0`（通过 stat/hook 或检查 `gitCache` 中 `tracker.Offset == 0` 验证）。
   - 创建两个 linked worktree（`wt-a` 分支 `feat/a`、`wt-b` 分支 `feat/b`），在主仓库下打开两个 `agy` 格子并分别绑定 `conv-a`、`conv-b`：
     - `conv-a` 的 transcript 写入 `edit_file` 命中 `wt-a`；`conv-b` 的 transcript 写入 `run_command` 命中 `wt-b`。
     - 刷新两个格子后，断言格子 A 收到 `branch="feat/a", isWorktree=true, manual=false, hasWorktrees=true`，格子 B 收到 `branch="feat/b", isWorktree=true`。
   - 删除 `wt-a` 目录与 `.git/worktrees/wt-a`，再次刷新格子 A，断言自动回落 `branch="main", isWorktree=false`。
2. `TestListAndSelectGitWorktree_ManualOverrideAndAutoReset`：
   - `agy` 格子调用 `ListGitWorktrees`：断言 `CanAuto == true`、包含主目录和 linked worktree。
   - `plain` 格子调用 `ListGitWorktrees`：断言 `CanAuto == false`。
   - 调用 `SelectGitWorktree(paneID, wtGitDir)`：断言立即发出 `pane:git`（`manual: true`, `branch: "feat/b"`），之后即使 `transcript.jsonl` 切到别的 worktree 仍保持手动锁定；若手动绑定的 worktree 被删除则自动回落主目录并解除锁定。
   - 调用 `SelectGitWorktree(paneID, "")`：恢复 `auto` 模式并立即刷新。
   - 传入非法/不属于该仓库的 `gitDir` 时返回错误。
3. `TestRefreshGit_TransientReadFailurePreservesBranch`：
   - 初始刷新为 `"main"`；随后注入 `readBranchFn` 首次返回错误、第二次返回 `"feat/x"`（模拟 `HEAD` 原子替换瞬间），断言经过重试后直接发出 `"feat/x"` 且中间未发出空分支事件。
   - 注入 `readBranchFn` 连续两次失败但 `gitDir` 目录仍存在，断言不发出清空事件且保留 `"main"` 缓存；真正删除 `gitDir` 后刷新发出 `branch=""`。
4. `TestEmitterConvTriggersAsyncRefreshGit`：
   - 调用 `emitter{app}.Conv(paneID, "conv-a")` 后，断言收到 `pane:conv` 且随后异步收到更新后的 `pane:git`。

- [ ] **Step 2: Run tests to verify they fail**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test . -run "TestRefreshGit|TestListAndSelectGitWorktree|TestEmitterConv" -v`
Expected: FAIL with undefined `ListGitWorktrees` / `SelectGitWorktree` / payload mismatch.

- [ ] **Step 3: Implement backend worktree tracking and bindings in `app.go`**

在 `app.go` 中：
- 新增常量 `defaultBrainRoot = "\\\\wsl.localhost\\AgentDeck\\home\\agentdeck\\.gemini\\antigravity-cli\\brain"`、`defaultHeadRetryDelay = 30 * time.Millisecond`。
- 在 `App` 结构体增加可测试字段：`brainRoot string`、`listWorktreesFn func(dir string) (string, []gitinfo.Worktree, error)`、`headRetryDelay time.Duration`。
- 扩展 `gitCacheEntry` 保存 `mode`（`""`/`"auto"`/`"manual"`）、`pinnedGitDir`、`tracker gitinfo.TranscriptState` 以及上次发出的展示快照（`branch`, `worktree`, `isWorktree`, `manual`, `hasWorktrees`）。
- 升级 `refreshPaneGit(p pane.Info, explicit bool)`（调用处传入完整 `pane.Info` 获取 `Dir`、`ConvID`、`Mode`）：
  1. 若测试注入了 `findGitDirFn` / `readBranchFn` 且未注入 `listWorktreesFn`，保留兼容单仓库路径（仍支持既有测试）；常规路径调用 `gitinfo.ListWorktrees(p.Dir)`。
  2. 仅当存在至少一个 linked worktree（`len(worktrees) > 1` 或存在 `!wt.IsMain`）且 `mode != "manual"` 且 `p.Mode == string(pane.ModeAgy)` 且 `p.ConvID != ""` 时，调用 `gitinfo.UpdateTranscriptWorktree` 更新 `tracker`。
  3. 确定目标 `activeGitDir`：
     - `manual` 模式：若 `pinnedGitDir` 仍在有效 `worktrees` 列表中则使用之，否则自动清除 `pinnedGitDir` 并切回 `auto`（若 `agy` 且有效 `detectedGitDir` 存在则回落 `detectedGitDir`，否则回落 `startupGitDir`）。
     - `auto` 模式：若 `tracker.DetectedGitDir` 仍在有效 `worktrees` 列表中则使用之，否则清除 `tracker.DetectedGitDir` 并回落 `startupGitDir`。
  4. 读取目标 `activeGitDir` 的分支（遇到错误且 `os.Stat(activeGitDir)` 仍成功时等待 `headRetryDelay` 重试一次；重试仍失败且目录仍在则跳过更新保留上次有效分支，防闪断）。
  5. 当展示快照任一字段变化（或 `explicit && !prev.refreshed && branch != ""`）时，发出 `pane:git` 负载 `map[string]any{"id": id, "branch": ..., "worktree": ..., "isWorktree": !gitinfo.SameGitDir(activeGitDir, startupGitDir), "manual": mode == "manual", "hasWorktrees": hasLinked}`。
- 实现 `ListGitWorktrees(paneID string)` 与 `SelectGitWorktree(paneID, gitDir string)`（带 `a.wait()` 与 `gitReadTimeout`）。
- 在 `emitter.Conv(id, convID)` 发出 `pane:conv` 后异步触发 `go e.a.RefreshGit(id)`（仅当 `e.a.mgr != nil`）。

- [ ] **Step 4: Run Go test suite to verify all tests pass**

Run: `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./... -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add app.go app_test.go
git commit -m "feat(app): track per-pane git worktrees and add switcher bindings"
```

---

### Task 4: 前端分支展示模型、API 类型与单元测试（`frontend/src`）

**Files:**
- Create: `frontend/src/git-branch.ts`
- Create: `frontend/src/git-branch.test.ts`
- Modify: `frontend/src/api.ts`

**Interfaces:**
- Consumes: 后端 Task 3 约定的 `pane:git` 事件负载、`ListGitWorktrees`、`SelectGitWorktree`；`PaneStatus`（`frontend/src/status.ts`）
- Produces:
  - `export type PaneGitPayload = { id: string; branch: string; worktree?: string; isWorktree?: boolean; manual?: boolean; hasWorktrees?: boolean }`
  - `export type GitWorktreeItem = { path: string; gitDir: string; branch: string; isMain: boolean; isStartup: boolean; active: boolean }`
  - `export type GitWorktreeList = { mode: 'auto' | 'manual'; activeGitDir: string; startupGitDir: string; canAuto: boolean; items: GitWorktreeItem[] }`
  - `export type BranchDisplay = { visible: boolean; text: string; title: string; clickable: boolean; isWorktree: boolean; manual: boolean }`
  - `export function formatBranchDisplay(payload: PaneGitPayload): BranchDisplay`
  - `export function worktreeLabel(item: GitWorktreeItem): string`
  - `export function shouldRefreshGitOnStatusTransition(prev: PaneStatus, next: PaneStatus): boolean`
  - `api.listGitWorktrees(id: string): Promise<GitWorktreeList>`
  - `api.selectGitWorktree(id: string, gitDir: string): Promise<void>`

- [ ] **Step 1: Write failing tests in `frontend/src/git-branch.test.ts`**

覆盖以下用例：
1. `formatBranchDisplay`：
   - 空分支返回 `{ visible: false, text: '', title: '', clickable: false, isWorktree: false, manual: false }`。
   - 普通主仓库无 worktree：`text = '⎇ main'`，`clickable = false`，`title` 包含分支与目录。
   - 自动跟踪 linked worktree：`text = '⎇ feat/a'`，`isWorktree = true`，`manual = false`，`clickable = true`，`title` 包含 `Worktree：`、`自动跟踪` 与 `点击切换`。
   - 手动锁定状态：`manual = true`，`clickable = true`，`title` 包含 `手动锁定`。
   - 兼容旧载荷（仅传 `{ id, branch: 'main' }`）：正常显示 `⎇ main` 且不报错。
2. `worktreeLabel`：
   - `isMain: true` 返回 `主目录`；linked worktree 返回末尾目录名（兼容 `\` 与 `/` 分隔符）。
3. `shouldRefreshGitOnStatusTransition`：
   - `running -> done`、`running -> waiting` 返回 `true`；其余转移（`done -> running`、`running -> running`、`done -> done`）返回 `false`。

- [ ] **Step 2: Run Vitest to verify tests fail**

Run: `npm --prefix frontend test -- git-branch.test.ts`
Expected: FAIL with module `./git-branch` not found.

- [ ] **Step 3: Implement `frontend/src/git-branch.ts` and update `frontend/src/api.ts`**

- 在 `frontend/src/git-branch.ts` 实现上述类型与纯函数。
- 在 `frontend/src/api.ts` 导出 `PaneGitPayload`、`GitWorktreeItem`、`GitWorktreeList` 并在 `api` 对象新增：
  - `listGitWorktrees: (id: string): Promise<GitWorktreeList> => app().ListGitWorktrees(id)`
  - `selectGitWorktree: (id: string, gitDir: string): Promise<void> => app().SelectGitWorktree(id, gitDir)`

- [ ] **Step 4: Run Vitest to verify tests pass**

Run: `npm --prefix frontend test`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add frontend/src/git-branch.ts frontend/src/git-branch.test.ts frontend/src/api.ts
git commit -m "feat(frontend): add git worktree branch model and API bindings"
```

---

### Task 5: 标题栏分支点击切换菜单、自动刷新接入与全量验证（`frontend/src`）

**Files:**
- Modify: `frontend/src/pane-view.ts`
- Modify: `frontend/src/main.ts`
- Modify: `frontend/src/style.css`

**Interfaces:**
- Consumes: Task 4 的 `formatBranchDisplay`、`worktreeLabel`、`shouldRefreshGitOnStatusTransition`、`PaneGitPayload`、`GitWorktreeList`、`api.listGitWorktrees`、`api.selectGitWorktree`、`api.refreshGit`
- Produces:
  - `PaneHooks.onBranchClick?: (id: string, anchor: HTMLElement) => void`
  - `PaneView.setBranch(payload: string | PaneGitPayload)`
  - 标题栏分支下拉菜单与 `tickStatus` / `window focus` 自动刷新接线

- [ ] **Step 1: Update `frontend/src/pane-view.ts`**

- 在 `PaneHooks` 新增 `onBranchClick?: (id: string, anchor: HTMLElement) => void`。
- 为 `this.branchEl` 绑定事件：
  - `mousedown`：仅当当前分支可点击（`this.branchEl.classList.contains('clickable')`）时 `e.stopPropagation()`，避免拖拽标题栏；仍调用 `this.hooks.onFocus(this.id)`。
  - `click`：可点击时 `e.stopPropagation()` 并调用 `this.hooks.onBranchClick?.(this.id, this.branchEl)`。
- 更新 `setBranch(payload: string | PaneGitPayload)`：
  - 支持兼容字符串或 `PaneGitPayload`，调用 `formatBranchDisplay` 更新 `textContent`、`title`、`.hidden`、`.clickable`、`.worktree`、`.manual`。

- [ ] **Step 2: Update `frontend/src/main.ts` and `frontend/src/style.css`**

在 `frontend/src/main.ts` 中：
- 新增轻量工作树选择浮层 `wtMenu`（`<div class="menu wt-menu hidden"></div>`）：
  - 与右键菜单 `menu` 互斥（打开一个时先隐藏另一个）；点击外部 `mousedown` 或 `Escape` 隐藏并恢复焦点。
  - `showWorktreeMenu(id: string, anchor: HTMLElement)`：调用 `api.listGitWorktrees(id)`；失败或空列表时 `toast` 提示并顺带 `api.refreshGit(id)`；成功时按以下结构渲染：
    - 当 `list.canAuto` 为 `true` 时顶部渲染「自动跟踪」项（`list.mode === 'auto'` 时显示 `✓`），点击调用 `api.selectGitWorktree(id, '')`；后接分隔线 `.menu-sep`。
    - 渲染 `list.items` 每项：勾选标记（`item.active`）、`worktreeLabel(item)`、右侧分支名 `item.branch || 'detached'`，整行 `title = item.path`；点击调用 `api.selectGitWorktree(id, item.gitDir)`。
  - 按 `anchor.getBoundingClientRect()` 定位在分支徽章下方，并裁剪到窗口可视范围内。
- 在 `addView` 传入 `onBranchClick: (id, anchor) => void showWorktreeMenu(id, anchor)`。
- 更新 `pane:git` 订阅：`onEvent<PaneGitPayload>('pane:git', (payload) => views.get(payload.id)?.setBranch(payload))`。
- 在 `tickStatus()` 中记录 `prevStatus = v.status.status`，当 `shouldRefreshGitOnStatusTransition(prevStatus, state.status)` 为 `true` 时调用 `api.refreshGit(v.id).catch(() => {})`。
- 在 `window.addEventListener('focus', ...)` 中除 `clearFocusedUnread()` 外，对当前焦点格子调用 `if (focused) api.refreshGit(focused).catch(() => {})`。
- 在全局 `keydown` 中补充：`if (e.key === 'Escape' && !wtMenu.classList.contains('hidden'))` 隐藏 `wtMenu` 并阻止冒泡。

在 `frontend/src/style.css` 中：
- 为 `.titlebar .branch.clickable` 增加 `cursor: pointer; border-radius: 3px; padding: 0 4px;` 及 `:hover` 轻微提亮。
- 为 `.titlebar .branch.worktree` 增加轻底色/细边框视觉标识；`.titlebar .branch.manual` 保持清晰可辨识。
- 新增 `.menu-sep`、`.wt-menu .wt-check`、`.wt-menu .wt-branch` 样式，沿用 `#252525` / `#444` 深色主题。

- [ ] **Step 3: Run full backend, frontend, build, and guardrail checks**

Run:
1. `export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH" && go test ./...`
2. `npm --prefix frontend test`
3. `npm --prefix frontend run build`
4. `bash scripts/check-no-powershell.sh`

Expected: 全部命令退出码为 `0` 且无失败用例。

- [ ] **Step 4: Commit**

```bash
git add frontend/src/pane-view.ts frontend/src/main.ts frontend/src/style.css
git commit -m "feat(ui): add worktree branch switcher menu and auto-refresh hooks"
```
