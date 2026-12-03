# superTer 文件打开方式与客户端设置设计

日期：2026-12-03

## 1. 目的与背景

目前 `superTer` 点击终端中的任意文件或目录路径时，后端 [app.go](file:///mnt/d/project/superTer/app.go) 的 `OpenInEditor` 统一拼装 `vscode://file/...` URL，经 [sys_windows.go](file:///mnt/d/project/superTer/sys_windows.go) 的 Win32 `ShellExecuteW` 交给 VS Code 打开。

日常使用中，终端输出常出现 `.xls`/`.xlsx` 等办公文档、PDF、图片与音视频文件。用户希望这类文件点击后直接按 Windows 默认关联程序打开（例如 Excel），代码文件、带行号的路径、`csv`/`md`/`txt`/`html`/`svg`/`xml` 等文本兼文档格式以及文件夹继续用 VS Code 打开，并在 superTer 客户端内提供设置界面，随时调整各类文件的打开方式。

## 2. 目标、范围与反目标

- **目标**
  1. 点击终端中的文件路径或目录路径时，后端按配置在 **VS Code** 与 **Windows 系统默认程序**之间自动分流。
  2. 在客户端内提供「打开方式设置」弹窗，可通过格子标题栏右键菜单与快捷键 `Ctrl+Shift+,` 唤出，修改后立即保存到 `state.json` 并生效。
  3. 首次启动预置常见办公文档、PDF、图片和音视频走系统默认程序；代码文件、文本边缘格式、带行号的路径与文件夹默认走 VS Code。
  4. 对脚本与可执行文件提供安全护栏，防止误点击终端里的路径触发系统执行。
  5. 打开失败或触发安全拦截时，界面弹出与实际打开方式一致的准确提示，并附带完整路径。
- **本版本范围**
  - 打开方式支持 **VS Code** 与 **系统默认程序** 两种模式，具体软件复用 Windows 自身的文件关联；自定义任意本机 `.exe` 路径与命令行参数模板留待后续有需要时扩展。
  - 终端内保持单击路径直接按规则打开；修饰键临时切换打开方式（如 `Alt+点击`）留待后续扩展。
  - 复用现有终端路径识别与存在性校验链路（[link-detect.ts](file:///mnt/d/project/superTer/frontend/src/link-detect.ts)、[pane-links.ts](file:///mnt/d/project/superTer/frontend/src/pane-links.ts)、`App.ResolvePaths`）。
- **反目标**
  - 任何路径调用 `powershell.exe` / `pwsh.exe`（沿用项目零 PowerShell 约束，`scripts/check-no-powershell.sh` 退出码保持为 `0`）。
  - 点击 `.exe`/`.msi`/`.bat`/`.cmd`/`.ps1` 等可执行文件或脚本时触发系统运行。
  - 设置弹窗打开期间键盘输入泄漏到背后终端，或关闭后丢失当前格子焦点。
  - 升级后覆盖 `state.json` 中已有字段，或用户主动清空规则列表后在重启时被重新填回预置项。

## 3. 约束

- 后端打开文件全程使用 Go 标准库与 Win32 `ShellExecuteW`，零 PowerShell 调用；[sys_other.go](file:///mnt/d/project/superTer/sys_other.go) 继续提供非 Windows 空实现。
- 保持 `%LOCALAPPDATA%\superTer\state.json` 向后兼容：保留已有字段，新增字段缺失时按默认规则平滑初始化。
- 沿用现有深色主题、`#main` 设为 `inert` 的模态框机制以及 `Ctrl+Shift` 快捷键体系。
- 路由判定、后缀归一化与配置校验逻辑抽成可单元测试的纯函数模块。

## 4. 方案选择

| 方案 | 特点 | 结论 |
|---|---|---|
| **方案 A：内置「打开方式设置」弹窗（VS Code / 系统默认程序双模式）** | `state.json` 持久化默认方式、文件夹方式与按后缀覆盖规则；弹窗通过右键菜单与 `Ctrl+Shift+,` 唤出；后端复用 `ShellExecuteW`；具体软件依赖 Windows 默认文件关联 | **用户选定** |
| 方案 B：方案 A + `Alt+点击` 临时切换 | 在方案 A 基础上支持按住 `Alt` 临时改用另一种方式打开；代码增量小，增加了一条需记忆的点击修饰键 | 放弃 |
| 方案 C：支持为任意后缀指定本机 `.exe` 程序 | 每条规则可挑选本机 `.exe` 路径；无需改 Windows 全局关联，配置界面、失效校验与参数转义复杂度明显提高 | 放弃 |

选择理由：方案 A 直接复用现有 `ShellExecuteW` 与 `state.json` 体系，设置界面清爽直观，覆盖日常办公/媒体/代码分流需求的同时省去了维护外部 `.exe` 路径与参数转义的负担。

## 5. 行为与设计细节

### 5.1 路由判定与安全护栏（后端 `internal/filelink`）

点击一个已通过 `ResolvePaths` 校验存在的 Windows 绝对路径 `winPath`（以及可选的 1-based `line`、`col`）时，后端先通过带 300ms 超时的 `stat` 判断目标是否为目录（若 `stat` 超时或失败则按普通文件继续分流），再按以下优先级决定打开方式：

1. **目录路径（`isDir == true`）**
   - 读取 `config.DirMode`：
     - `vscode`（默认）：拼装 `VSCodeURL(winPath, 0, 0)`，调用 `ShellExecuteW("open", url)`。
     - `system`：直接将 `winPath` 传给 `ShellExecuteW("open", winPath)`，由 Windows 资源管理器打开。
2. **脚本与可执行文件安全护栏（始终优先于用户配置）**
   - 提取文件后缀（`filepath.Ext(winPath)` 转小写并去掉前导 `.`）。
   - **脚本类后缀**（`bat`, `cmd`, `ps1`, `psm1`, `psd1`, `vbs`, `vbe`, `js`, `jse`, `wsf`, `wsh`, `hta`, `reg`, `sh`）：强制走 **VS Code** 打开，即使默认方式被设为 `system` 或配置文件被手动修改，也避免直接执行脚本。
   - **可执行/快捷方式类后缀**（`exe`, `msi`, `msp`, `com`, `scr`, `pif`, `cpl`, `msc`, `lnk`, `url`, `inf`, `jar`）：禁止走系统默认执行。若按配置解析结果为 `system`，后端直接返回拦截错误且不调用 `ShellExecuteW`；若按配置解析结果为 `vscode`，继续交给 VS Code。
3. **带行号的路径（`line > 0`）**
   - 凡附带有效行号的路径（如 `app.go:12`、`doc.md#L5`），固定走 **VS Code**（`VSCodeURL(winPath, line, col)`）以保留跳行能力，不受 `defaultMode` 与后缀规则影响。
4. **普通文件按后缀匹配**
   - 无后缀文件不匹配后缀规则，直接使用 `config.DefaultMode`。
   - 有后缀文件在 `config.Rules` 中查找精确匹配（大小写不敏感）：命中则采用该规则的 `mode`，未命中则采用 `config.DefaultMode`。
5. **调用 `ShellExecuteW` 与错误反馈**
   - `vscode` 模式：打开 `filelink.VSCodeURL(winPath, line, col)`；失败时返回 `无法用 VS Code 打开：<winPath>`。
   - `system` 模式：直接打开清洗后的 Windows 绝对路径 `winPath`（支持 `D:\...` 与 `\\wsl.localhost\AgentDeck\...`，不做 URL 编码）；失败时返回 `无法用系统默认程序打开：<winPath>`（若 Win32 返回 `SE_ERR_NOASSOC` 即错误码 `31`，可补充说明未关联默认应用）。
   - 安全拦截：返回 `为防止误运行，已拦截用系统默认程序打开：<winPath>`。
   - 前端 [pane-links.ts](file:///mnt/d/project/superTer/frontend/src/pane-links.ts) 捕获失败后直接展示后端返回的错误文案，缺省时回退为 `无法打开：<resolved>`。

### 5.2 数据结构与预置规则（`internal/state`）

扩展 [state.go](file:///mnt/d/project/superTer/internal/state/state.go) 中的 `State` 结构，沿用现有 `Snippets` + `SnippetsSeeded` 的一次性预置机制：

```go
type FileOpenMode string // "vscode" | "system"

type FileOpenRule struct {
    Ext  string       `json:"ext"`  // 归一化小写后缀，不含前导点，如 "xlsx"
    Mode FileOpenMode `json:"mode"` // "vscode" | "system"
}

type FileOpenConfig struct {
    DefaultMode FileOpenMode   `json:"defaultMode"` // 默认 "vscode"
    DirMode     FileOpenMode   `json:"dirMode"`     // 默认 "vscode"
    Rules       []FileOpenRule `json:"rules"`
}
```

`State` 新增字段：
- `FileOpen FileOpenConfig` (`json:"fileOpen,omitempty"`)
- `FileOpenSeeded bool` (`json:"fileOpenSeeded,omitempty"`)

**首次预置默认值（`DefaultFileOpenConfig()`）**：
- `DefaultMode`: `"vscode"`
- `DirMode`: `"vscode"`
- `Rules`（全部预置为 `"system"`）：
  - 办公文档：`xls`, `xlsx`, `xlsm`, `xlsb`, `doc`, `docx`, `ppt`, `pptx`, `wps`, `et`, `dps`
  - PDF：`pdf`
  - 图片：`png`, `jpg`, `jpeg`, `gif`, `bmp`, `webp`, `ico`, `tif`, `tiff`, `heic`
  - 音视频：`mp3`, `wav`, `flac`, `m4a`, `mp4`, `mkv`, `avi`, `mov`, `webm`

**归一化与校验规则**：
- 后缀清洗：去首尾空白、去掉前导 `.`、转小写；合法后缀匹配 `^[a-z0-9]{1,16}$`。
- 去重：规则列表按后缀去重，重复项以靠后的配置覆盖前项。
- 护栏校验：保存配置时，若某条规则的后缀属于脚本类或可执行类安全护栏且 `mode == "system"`，拒绝保存并返回明确错误提示。
- 兜底兼容：读取 `state.json` 时，若 `DefaultMode` 或 `DirMode` 为空或非法值，自动回落为 `"vscode"`。
- 清空保留：用户删除全部规则后保存时，`FileOpenSeeded` 保持 `true`，重启后维持空列表；仅在点击「恢复默认」时还原为 `DefaultFileOpenConfig()`。

### 5.3 后端绑定（`app.go`）

新增或调整以下 Wails 绑定（均复用现有 `a.wait()` 与 `a.stMu` 锁）：
- `GetFileOpenConfig() state.FileOpenConfig`：首次读取且 `!FileOpenSeeded` 时写入默认配置并落盘；返回归一化后的配置副本。
- `SaveFileOpenConfig(cfg state.FileOpenConfig) (state.FileOpenConfig, error)`：校验并归一化配置，写入 `state.json`，返回归一化结果。
- `ResetFileOpenConfig() (state.FileOpenConfig, error)`：将 `FileOpen` 重置为 `DefaultFileOpenConfig()`，`FileOpenSeeded` 置 `true`，写入 `state.json` 并返回。
- 文件打开绑定（复用 `OpenInEditor(winPath string, line, col int) error` 或新增 `OpenPath`）：读取当前 `FileOpen` 配置，结合目录检测与安全护栏完成路由并打开。

### 5.4 客户端「打开方式设置」弹窗（前端）

- **入口与生命周期**
  - 格子标题栏右键菜单新增「打开方式设置」（快捷键标注 `Ctrl+Shift+,`）。
  - [keys.ts](file:///mnt/d/project/superTer/frontend/src/keys.ts) 新增 `'openSettings'` 动作，绑定 `Ctrl+Shift+,`（`e.code === 'Comma'`）。
  - 弹窗挂在 `document.body`（`#main` 之外），打开时关闭历史抽屉并将 `#main.inert = true`；与其他模态弹窗（目录选择器、指令面板、多行输入框）保持一致的互斥切换与 `Esc` 关闭逻辑，关闭后焦点自动回到当前活动格子。
  - 复用 `trapTab` 保持 `Tab` / `Shift+Tab` 焦点在弹窗内循环。
- **界面结构与交互**
  1. **标题栏**：标题「打开方式设置」与关闭按钮 `×`。
  2. **基础设置区**：
     - **默认打开方式**：两项切换 `VS Code` / `系统默认程序`，附简短说明（未命中下方规则的普通文件使用此方式，带行号路径固定走 VS Code）。
     - **文件夹打开方式**：两项切换 `VS Code` / `资源管理器`。
  3. **后缀规则区**：
     - **添加规则行**：后缀输入框（支持单条如 `.csv` / `csv`，也支持逗号或空格分隔一次添加多个）+ 打开方式选择（`系统默认程序` / `VS Code`）+「添加」按钮（支持按 `Enter` 提交）；输入非法后缀或试图将受保护后缀设为系统默认程序时，显示行内错误提示。
     - **规则列表**：展示全部已配置后缀，每项可直接切换 `系统默认程序` / `VS Code` 或点击删除；列表为空时显示引导说明。
  4. **底部操作栏**：
     - 左侧安全提示：脚本固定用 VS Code，可执行文件禁止用系统默认程序运行。
     - 右侧「恢复默认」按钮：一键还原预置配置并即时保存。
- **加载与保存状态**
  - 沿用 [snippet-palette.ts](file:///mnt/d/project/superTer/frontend/src/snippet-palette.ts) 的防竞态加载与串行保存模式：打开时异步拉取最新配置，加载完成前禁用修改控件；每次修改立即调用后端保存，保存失败时回滚界面状态并展示行内错误提示。

## 6. 交给构建者决定

- 弹窗内后缀规则列表的具体排版（紧凑行列表或按类别/方式分组展示）、尺寸与样式细节（沿用现有 `#1a1a1a` / `#242424` 深色主题）。
- 弹窗中是否增加后缀搜索筛选框。
- 后端是直接复用 `OpenInEditor` 绑定名还是新增 `OpenPath`（需确保前端调用、错误提示与测试同步一致）。
- 前端纯逻辑模块（后缀输入解析、规则更新、护栏校验）与 Go 单元测试的文件拆分方式。
