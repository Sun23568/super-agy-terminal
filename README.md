# superTer (super-agy-terminal)

面向 Windows 的 `agy`（Antigravity CLI）与 `cmd` 多窗格桌面终端，基于 Go、Wails v2、TypeScript、xterm.js 与 Windows ConPTY 构建。

## 核心特性

- **多窗格切分与拖拽布局**：支持向右/向下切分、拖动分隔条调整比例、拖拽标题栏移动窗格位置以及单格放大/还原；同时支持 `agy` 会话窗格与干净 `cmd` 窗格。
- **会话历史与目录分组恢复**：会话建立、恢复、重命名、修改配色及关闭时自动持久化到历史记录；侧边历史面板按工作目录分组、支持折叠与按名称搜索，点击即可恢复历史会话或直接聚焦到已打开的对应窗格。
- **工作目录快速切换**：内置目录选择器（最近目录列表与系统目录浏览），支持路径校验与最近目录管理。
- **Git 分支与状态提示**：窗格标题栏自动显示当前工作目录的 Git 分支，定时刷新并在切换焦点时主动刷新；`agy` 窗格提供运行/完成状态指示、未读高亮、窗格闪烁与后台任务栏闪烁提醒。
- **高效输入辅助**：内置可自定义的指令片段面板与多行输入编辑器，支持按窗格独立缩放字体大小。
- **文件拖放与编辑器直达**：将本地文件拖入窗格时自动格式化路径（`agy` 窗格自动换算为 `/mnt/<盘符>/...` 或 WSL 路径，`cmd` 窗格保留 Windows 路径并按需加引号）；终端输出中的本地文件路径支持识别，按住 `Ctrl+左键点击` 打开。
- **PowerShell 启动巡检**：后台定时检查窗格子进程树，发现启动 PowerShell 进程时在标题栏与界面弹出告警。

## 快捷键一览

| 快捷键 | 功能 |
| --- | --- |
| `Ctrl+Shift+D` | 向右切分新建 `agy` 窗格 |
| `Ctrl+Shift+E` | 向下切分新建 `agy` 窗格 |
| `Ctrl+Shift+N` | 新建干净 `cmd` 窗格 |
| `Ctrl+Shift+O` | 打开目录选择器新建 `agy` 窗格 |
| `Ctrl+Shift+G` | 更改当前窗格工作目录（带走当前 `agy` 对话） |
| `Ctrl+Shift+R` | `Ctrl+C` 退出后原地重新进入当前对话 |
| `Ctrl+Shift+Backspace` | 一键清空当前对话输入框（终端输入框 / 多行输入浮层） |
| `Ctrl+Shift+U` | 打开 / 关闭账号用量面板（`/usage`） |
| `Ctrl+Shift+M` | 循环切换当前 `agy` 格子的权限标准（自动 / 默认通过 / 询问 / 默认不通过） |
| `Ctrl+Shift+W` | 关闭当前窗格 |
| `Ctrl+Shift+Enter` | 放大 / 还原当前窗格 |
| `Ctrl+Shift+H` | 打开 / 收起历史窗口侧边栏 |
| `Ctrl+Shift+方向键` | 切换焦点到相邻窗格 |
| `Ctrl+Shift+C` / `Ctrl+Shift+V` | 复制选中文本 / 粘贴剪贴板内容 |
| `Ctrl+Shift+P` | 打开 / 关闭指令片段面板 |
| `Ctrl+Shift+I` | 打开 / 关闭多行输入编辑器 |
| `Ctrl+Shift+=` / `Ctrl+Shift+-` | 增大 / 减小当前窗格字号 |
| `Ctrl+Shift+0` | 恢复当前窗格默认字号 |

其他交互：双击标题栏名称可重命名窗格；在窗格内右键可打开快捷菜单并切换标题栏配色；按 `Esc` 可关闭历史面板或各类弹窗。

## 运行环境要求

- **操作系统**：Windows 10 / 11（需支持 ConPTY 并安装 WebView2 Runtime）
- **CLI 与 WSL**：已安装 `agy`（默认查找 `PATH` 或 `%LOCALAPPDATA%\agy\launch\agy.cmd`）以及 WSL 发行版 `AgentDeck`
- **开发环境**（构建与测试）：Go 1.26+、Node.js（含 npm）、Wails v2 CLI

## 开发、测试与构建

### 前端测试与构建

```bash
npm --prefix frontend install
npm --prefix frontend test
npm --prefix frontend run build
```

### 后端测试

在 Windows 终端中运行：

```bash
go test ./...
```

### 构建 Windows 可执行文件

在 WSL / Linux 环境交叉编译：

```bash
./scripts/build.sh
```

或在 Windows 环境直接运行：

```bash
wails build -platform windows/amd64 -skipbindings -webview2 error -clean -o superTer.exe
```

构建产物输出至 `build/bin/superTer.exe`。

## 本地数据目录

运行时数据默认保存在 `%LOCALAPPDATA%\superTer\`：

- `history.json`：会话历史记录
- `state.json`：最近工作目录与自定义指令片段
- `panes/`：窗格会话日志目录
- `shim/`：`agy` 垫片脚本目录
- `webview/`：WebView2 用户数据目录

## 项目结构

```text
.
├── main.go                 # Wails 应用入口与窗口配置
├── app.go                  # 前后端绑定接口、Git 轮询、路径解析与进程守护
├── frontend/
│   └── src/
│       ├── main.ts         # 布局渲染、快捷键、菜单、拖放与事件分发
│       ├── pane-view.ts    # xterm.js 窗格封装与标题栏交互
│       ├── history-panel.ts# 历史记录侧边栏（按目录分组与搜索）
│       ├── dir-picker.ts   # 目录选择器弹窗
│       ├── snippet-palette.ts # 指令片段面板
│       ├── composer.ts     # 多行输入编辑器
│       ├── pane-links.ts   # 终端文件路径链接识别与跳转
│       └── status.ts       # 窗格运行状态与未读提醒状态机
├── internal/
│   ├── pane/               # 窗格生命周期、模式与历史持久化管理
│   ├── history/            # 历史记录 JSON 原子读写存储
│   ├── state/              # 最近目录与指令片段配置持久化
│   ├── pty/                # Windows ConPTY 封装
│   ├── convlog/            # agy 对话 ID 跟踪
│   ├── shim/               # agy 垫片安装与定位
│   ├── gitinfo/            # Git 仓库与分支读取
│   ├── filelink/           # 路径换算与 vscode:// 链接生成
│   ├── psguard/            # PowerShell 进程树检测
│   ├── paths/              # Windows / WSL 路径换算与数据目录
│   ├── naming/             # 默认窗格命名
│   └── palette/            # 标题栏预设色板
└── scripts/
    ├── build.sh            # WSL 交叉编译脚本
    └── check-no-powershell.sh
```
