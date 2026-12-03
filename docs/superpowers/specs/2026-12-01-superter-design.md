# superTer 超级终端设计

日期：2026-12-01

## 1. 目的与背景

用户在 Windows 上用 agy 同时推进多个开发任务，需要一个"超级终端"：

- 一个大窗口里同时看到 4 个或更多终端格子，每格跑一个 cmd + agy。
- 每格有醒目的彩色名字，一眼区分各自在做的工作。
- 关闭的格子随时能从历史里按名字找回，并接着原来的 agy 对话继续干。

**硬约束**：这台电脑没有 PowerShell 权限。超级终端自身、它启动的进程、构建产物的运行过程，全程只允许 cmd.exe，任何环节调用 powershell.exe / pwsh.exe 都会失败。

## 2. 现状（已核实）

用户在任意目录的 cmd 里输入 `agy`，命中的是 PATH 第一位的：

`C:\Users\sunyanzhao\AppData\Local\agy\launch\agy.cmd`

内容为：

```bat
@echo off
setlocal DisableDelayedExpansion
"%SystemRoot%\System32\wsl.exe" -d AgentDeck --exec env HTTP_PROXY=http://127.0.0.1:7897 HTTPS_PROXY=... GRPC_PROXY=... NO_PROXY=localhost,127.0.0.1,::1 ... /usr/local/bin/agy --model "Gemini 4 Neon (High)" %*
exit /b %errorlevel%
```

由此可知：

- agy 本体是 WSL 发行版 **AgentDeck** 里的 Linux 版 `/usr/local/bin/agy`，命令执行用 bash。AgentDeck 内关闭了 Windows 互操作，agy 调用不到 powershell.exe。用户已确认接受这种方式（下称"方式一"）。
- `%*` 原样透传参数，因此 cmd 里执行 `agy -r <对话ID>` 即可恢复对话。
- wsl.exe 会把 cmd 的当前目录（如 `D:\project\x`）映射为 `/mnt/d/project/x`，agy 的工作区随之确定。
- agy 相关能力（已在 AgentDeck 内验证）：
  - `agy --conversation <ID>` / `-r <ID>`：恢复指定对话。
  - `agy --log-file <路径>`：指定本次会话的日志文件。日志里新建对话时会写一行 `Created conversation <UUID>`，之后持续出现 `Streaming conversation <UUID>`。
  - `~/.gemini/antigravity-cli/history.jsonl`：每条用户输入一行 JSON，含 `workspace` 和 `conversationId`，可作为备用线索。
  - `agy conversations list`：列出已保存对话（ID、修改时间、标题）。
- 同目录 `bin\agy.exe` 是 Windows 原生版 agy，本项目用不到它。

## 3. 目标

1. 单个桌面程序 `superTer.exe`，在一个大窗口里自由切分出多个终端格子，同时可见。
2. 每个格子运行 cmd.exe，默认在其中执行用户现有的 `agy` 命令。
3. 每格顶部有彩色标题条显示名字，标题条以外的区域全部留给终端内容。
4. 每个格子关闭时写入历史；历史侧边栏按彩色名字查找，点一下恢复为原名字、原颜色、原目录，并执行 `agy -r <ID>` 接上原对话。
5. 全程零 PowerShell。

## 4. 范围之外（本版本）

- 程序启动时自动还原上次布局。用户明确选择：每次启动都是空白布局，需要的格子从历史里逐个找回。
- 多个独立系统窗口、跨显示器拖拽。用户选择单个大窗口内部切分。
- 历史按目录、日期、对话内容搜索。用户明确只靠名字找。
- 使用 Windows 原生 agy.exe。
- 远程 / 多机同步。

## 5. 反目标（出现即视为失败）

- 任何路径拉起 powershell.exe / pwsh.exe，包括安装、首次运行、WebView2 检测、启动子进程、打开文件夹等。
- 名字显示挤占或遮挡终端内容。
- 关闭格子后丢失它的对话 ID，导致无法恢复。
- 恢复时开出第二个连到同一对话的格子（同一对话两个 agy 同时写）。

## 6. 方案选择

考虑过的方案：

| 方案 | 特点 | 结论 |
|---|---|---|
| **一、Go + Wails + xterm.js + ConPTY** | WebView2 外壳，界面用网页技术；Go 后端直接用 ConPTY 启动 cmd.exe；可在 WSL 里交叉编译出单个 exe | **用户选定** |
| 二、Electron + xterm.js + node-pty | 最成熟（VS Code 同款）；体积 150MB+；node-pty 原生模块需在 Windows 上装编译工具链，安装器常调用 PowerShell | 放弃 |
| 三、本地 Go 服务 + 浏览器标签页 | 最快；快捷键与浏览器冲突（Ctrl+W 关掉整页） | 放弃 |
| 改造 Windows Terminal / WezTerm | 支持分屏，做不出每格彩色标题条和按名字恢复 agy 对话 | 放弃 |

选择理由：零 PowerShell、可由 agy 在 WSL 侧直接产出 exe、单文件体积小、界面自由度够。

## 7. 已确定的行为

### 7.1 布局（用户选定：自由切分）

- 一个大窗口，内部可任意横切、竖切，拖动分隔线调整大小，格子数量不设上限，常用 4~6 个。
- 新开一格：对当前焦点格横切或竖切（两个快捷键 + 右键菜单）。
- 关闭一格：其余格子收拢占满空间。
- 当前格临时放大到全屏、再次触发还原（快捷键）。（提议，用户未否决）
- 拖动标题条可把格子挪到别的位置。（提议，用户未否决）

### 7.2 命名（用户选定：彩色标题条）

- 每格顶部一条窄标题条（约一行字高），背景色每格不同，左侧显示名字。
- 默认名 = 当前工作目录的最后一级目录名（如 `superTer`）；同名时自动加序号 `superTer-2`。（用户选定"先给默认名"）
- 双击标题条改名；颜色自动从调色板分配，可手动更换。（提议）
- 标题条右侧小字显示工作目录；焦点格的标题条高亮。（提议）

### 7.3 新建格子

- 默认：在指定目录打开 cmd.exe，并自动执行 `agy`。
- 也可选择只开一个干净的 cmd（不执行 agy）。
- 起始目录：新建时可选，默认沿用当前焦点格的目录。（提议）

### 7.4 关闭与历史

- 关闭一格（含整个程序退出时还开着的所有格）时，写入一条历史记录：
  - 名字、颜色、工作目录、agy 对话 ID、创建时间、关闭时间。
- 历史侧边栏平时收起，快捷键或按钮呼出。
- 每条记录渲染成它关闭前的彩色标题条样式；旁边小字显示关闭日期和目录，用于区分同名记录。
- 按关闭时间倒序；顶部搜索框按名字过滤。
- 点击记录：
  - 若该对话当前已在某格打开，直接聚焦那一格。
  - 否则在当前布局新开一格，名字与颜色沿用记录，进入原目录执行 `agy -r <对话ID>`。恢复后的格子关闭时更新同一条历史记录（保持一条对话一条记录）。
- 历史永久保留，可手动删除单条。
- 没有抓到对话 ID 的格子（例如开的是干净 cmd，或 agy 尚未建立对话）：仍写入历史，恢复时只按名字、颜色、目录打开 cmd，不执行 `agy -r`。

### 7.5 启动

- 每次启动为空白布局，自动打开一个默认格子（目录为用户主目录或上次使用的目录，二者择一由构建者决定）。

## 8. 关键技术点

### 8.1 零 PowerShell

- 子进程统一通过 ConPTY 直接启动 `%SystemRoot%\System32\cmd.exe`，用绝对路径，避免经过 `COMSPEC` 之外的任何 shell。
- 启动 agy 的方式：在 cmd 里输入 `agy ...`，复用用户现有的 `agy.cmd`（代理、模型参数都在里面）。
- 代码与依赖中禁止出现调用 powershell / pwsh 的路径。Wails 或其依赖若在运行时检测 WebView2、打开浏览器、打开目录等场景调用 PowerShell，需替换为直接的 Win32 API 或 cmd 实现。构建者需审查 Wails 运行时在 Windows 上的子进程调用。
- 自检：程序运行期间如检测到自身进程树下出现 powershell.exe / pwsh.exe，在对应格子标题条上醒目报警。（提议）

### 8.2 抓取对话 ID

- 每个运行 agy 的格子启动时带上 `--log-file`，路径为该格专属文件，放在 Windows 侧可直接读取的目录，例如：
  - Windows：`%LOCALAPPDATA%\superTer\panes\<格子ID>.log`
  - 传给 agy 的路径：`/mnt/c/Users/sunyanzhao/AppData/Local/superTer/panes/<格子ID>.log`（由程序在启动时把 Windows 路径换算为 /mnt 路径）
- 实际执行的命令形如：`agy --log-file /mnt/c/.../panes/<格子ID>.log`，恢复时为 `agy -r <ID> --log-file ...`。
- 程序持续跟踪该日志，以最后出现的 `Created conversation <UUID>` / `Streaming conversation <UUID>` 作为该格当前对话 ID（覆盖用户在 agy 内新开对话的情况）。
- 备用：日志抓取失败时，按 `history.jsonl` 中 workspace 与时间匹配。
- 需要构建者在实现初期先验证：日志行格式稳定、新对话第一条消息之前是否已写出 ID、`-r` 恢复时日志中的 ID 行。

### 8.3 数据存放

- `%LOCALAPPDATA%\superTer\history.json`：历史记录。
- `%LOCALAPPDATA%\superTer\panes\`：各格 agy 日志，格子关闭并写入历史后可清理。
- `%LOCALAPPDATA%\superTer\settings.json`：调色板、快捷键等。

### 8.4 构建与测试

- agy 运行在 AgentDeck（WSL），没有 Windows 互操作，可交叉编译 Windows exe（`GOOS=windows`），无法在 Windows 上运行测试。
- 每个可运行版本由用户在 Windows 上双击 `superTer.exe` 实测并反馈。
- 纯逻辑部分（布局树、历史读写、日志解析、路径换算）用 Go 单元测试在 WSL 内覆盖。

## 9. 审阅后补充的决定

### 9.1 运行环境（已核实）

- WebView2 Evergreen Runtime 已在系统级安装：`C:\Program Files (x86)\Microsoft\EdgeWebView\Application\158.0.4370.45`。构建时关闭 Wails 的 WebView2 引导安装，运行时缺失则直接报错提示，避免任何联网安装路径。
- WSL2 内核 6.18，Windows 版本满足 ConPTY（1809+）要求。
- PowerShell 封禁方式与未签名 exe 能否运行：已向用户确认，结果见 9.5。

### 9.2 格子内手动运行 agy 也要抓到对话 ID（构建者决定，已标注为我方决定）

- 每个格子的 cmd 环境中，PATH 最前面放一个 superTer 专用垫片 `agy.cmd`（位于 `%LOCALAPPDATA%\superTer\shim\`）。垫片调用用户原有的 `C:\Users\sunyanzhao\AppData\Local\agy\launch\agy.cmd`，并自动追加该格专属的 `--log-file`。
- 这样无论自动启动、用户退出后手动再敲 `agy`、干净 cmd 里后来手动跑 `agy`，还是 `agy -r xxx`，都写入同一个格子日志。
- 格子通过环境变量 `SUPERTER_PANE_ID` 告诉垫片自己的 ID。

### 9.3 历史记录以对话 ID 为主键（我方决定）

- 一条历史 = 一个 agy 对话。名字、颜色取自产生它的格子。
- 一个格子先后出现多个对话 ID 时：切换发生时，前一个对话立即写成一条历史记录（关闭时间 = 切换时间）；格子关闭时写入最后一个对话。
- 同名记录靠日期和目录区分。
- "该对话已在某格打开"按对话 ID 判断。
- 没有任何对话 ID 的格子，以格子 ID 为主键写一条记录。

### 9.4 关闭格子的行为（我方决定）

- 关闭格子不弹确认，立即关闭（历史可找回）。
- 关闭流程：先向格子发送 Ctrl+C 两次，等待最多 2 秒；然后结束 ConPTY 进程树；最后确保 AgentDeck 内对应的 agy 进程已退出。识别方式由构建者设计，例如按 `--log-file` 参数里的格子日志路径在 AgentDeck 内查找进程（`wsl.exe -d AgentDeck --exec pkill -f <日志路径>`，wsl.exe 直接调用，不经过任何 Windows shell）。
- 从历史恢复前，同样检查该对话是否还有残留 agy 进程，有则先清理。
- 整个程序退出时，对所有格子并行执行同一流程。

### 9.5 exe 运行权限（用户确认）

- 用户可以直接双击运行自己编译、未签名的 exe，无需考虑签名和目录限制。PowerShell 封禁只影响 PowerShell 本身。

## 10. 交给构建者决定

- 具体快捷键方案（需避开 agy / cmd 常用按键）。
- 调色板具体颜色、标题条高度与字体。
- 布局树的数据结构与拖拽交互细节。
- xterm.js 主题、字体、滚动缓冲大小。
- 启动时默认格子的目录（用户主目录或上次目录）。
- 项目目录结构、Wails 版本。
