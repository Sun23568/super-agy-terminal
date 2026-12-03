# superTer 剪贴板图片直接粘贴设计

日期：2026-12-03

## 1. 目的与背景

用户日常在 Windows 上通过 `superTer` 同时运行多个 `agy`（WSL `AgentDeck` 内的 Linux 版 Antigravity CLI，当前版本 `1.5.23`）和 `cmd` 格子。排查界面报错、样式或日志截图时，常常刚截完图就希望直接粘贴给 `agy`。

经调研，`agy` 原生支持图片输入，有两条链路：
1. **剪贴板直接读取**：收到粘贴键或空粘贴时，Linux 版 `agy` 调用 `wl-paste`（Wayland）或 `xclip`（X11）读取剪贴板。当前 `AgentDeck` 环境未安装这两款工具，且已关闭 WSL Windows 互操作，`agy` 自身缺少直读 Windows 剪贴板的通道。
2. **粘贴图片文件路径自动附加**：将本地图片路径通过终端括号粘贴送入提示框时，`agy` 会直接将其识别为图片附件（支持 PNG、JPEG、GIF、WebP、BMP、TIFF、SVG）。

目前 `superTer` 侧存在两处空白：
- [main.ts](file:///mnt/d/project/superTer/frontend/src/main.ts) 的 `paste()`（绑定于 [keys.ts](file:///mnt/d/project/superTer/frontend/src/keys.ts) 的 `Ctrl+Shift+V`）仅调用 `navigator.clipboard.readText()`，剪贴板内为图片数据时返回空字符串，终端无响应。
- [composer.ts](file:///mnt/d/project/superTer/frontend/src/composer.ts) 的多行输入框（`Ctrl+Shift+I`）当前只处理纯文本输入。

本设计补齐剪贴板图片粘贴链路：按下 `Ctrl+Shift+V`（以及在多行输入框内粘贴）时，由 `superTer` 读取剪贴板中的图片数据并落盘到本地缓存目录，再按目标格子类型将路径注入给 `agy` 或 `cmd`，全程保持零 PowerShell 约束。

## 2. 目标、范围与反目标

### 目标
1. 在 `agy` 终端格子里按 `Ctrl+Shift+V`，可直接把 Windows 剪贴板里的图片（截图工具、聊天软件、浏览器复制的图片等）附加到 `agy` 输入框，无需手动另存为本地文件。
2. 在干净 `cmd`（`plain`）格子里按 `Ctrl+Shift+V`，可将剪贴板图片落盘并粘贴格式化后的 Windows 路径。
3. 在多行输入框（`Ctrl+Shift+I`）里按 `Ctrl+V` 或 `Ctrl+Shift+V` 粘贴图片时，在文本框下方以缩略图附件条展示，支持删除、草稿随格子保留、只发图片或图文混发。
4. 保持现有纯文本粘贴行为完整可用；剪贴板同时含非空纯文本与图片时（如复制 Excel 表格）优先粘贴文本。
5. 临时落盘图片具备单张体积保护与启动自动清理机制，防止长期堆积占用磁盘。

### 本版本范围
- 处理剪贴板中的图片二进制数据（`image/png`、`image/jpeg`、`image/webp`、`image/gif`、`image/bmp`）。
- 磁盘上已有的本地文件继续通过现有文件拖放链路（`OnFileDrop` 与 [drop-paths.ts](file:///mnt/d/project/superTer/frontend/src/drop-paths.ts)）处理；资源管理器 `Ctrl+C` 复制文件对象（`CF_HDROP`）留待后续按需扩展。
- 终端视口内联渲染图片（Kitty 图形协议）、粘贴前图片裁剪/涂鸦、跨机同步均在本版本之外。

### 反目标（出现即视为失败）
- 任何路径调用 `powershell.exe` / `pwsh.exe`（沿用项目零 PowerShell 约束，`scripts/check-no-powershell.sh` 退出码保持为 `0`）。
- 破坏常规纯文本粘贴，或复制 Excel/Word 文本时误粘贴成位图截图。
- 在终端格子里按 `Ctrl+Shift+V` 粘贴图片后自动发出回车提交（应与拖放文件一致，等待用户补充文字或手动回车）。
- 过早删除临时图片，导致尚未提交的多行草稿或当前/近期恢复的 `agy` 对话读不到已引用图片。
- 超大剪贴板图片卡死界面，或临时目录无上限膨胀。

## 3. 约束

- 沿用 Go + Wails v2.17 + WebView2 + xterm.js 6 + ConPTY 架构，全程零 PowerShell，保持 WSL 交叉编译（`./scripts/build.sh`，`CGO_ENABLED=0`）可用。
- `agy` 运行在 WSL 发行版 `AgentDeck` 内；临时图片存放在 `%LOCALAPPDATA%\superTer\clipboard\`，通过现有 [paths.go](file:///mnt/d/project/superTer/internal/paths/paths.go) 的 `paths.WinToWSL` 换算为 `/mnt/<盘符>/.../superTer/clipboard/...`。
- 文件名仅包含 ASCII 安全字符，避免空格、中文或特殊符号触发额外的 shell 转义问题。
- 剪贴板类型判定、体积校验、路径格式化、落盘清理与多行输入框附件状态管理均抽成可单元测试的纯逻辑模块。

## 4. 方案选择

| 方案 | 特点 | 结论 |
|---|---|---|
| **方案一：前端 WebView2 读剪贴板 + Go 落盘 + 路径注入** | 复用 WebView2/Chromium 内置的 Windows 剪贴板图片解码能力，Go 后端只负责校验、落盘、清理与路径换算；不改动 WSL 环境，一套接口同时覆盖 `agy` 格子、多行输入框与干净 `cmd` 格子 | **用户选定** |
| 方案二：Go 后端直调 Win32 API 读剪贴板 + 落盘 + 路径注入 | 通过 `user32.dll` 直接读取 `PNG`/`CF_DIBV5`/`CF_DIB` 并自行转码 PNG；绕开 WebView2 权限依赖，需自行维护各类 DIB 位图头与通道边界 | 保留为读取层兜底 |
| 方案三：在 `AgentDeck` WSL 侧桥接 `wl-paste`/`xclip` | 走 `agy` 原生剪贴板读取链路，无需管理本地缓存目录；强依赖修改 WSL 环境，且只覆盖 `agy` 终端，多行输入框与干净 `cmd` 格子仍需另建落盘路径 | 放弃 |

选择理由：方案一改动最小、零 WSL 环境侵入，能统一覆盖全部三个使用入口；若前置实测发现 WebView2 剪贴板读取存在权限或特定截图格式受限，只需将“读取剪贴板图片”这一薄层替换为方案二的 Go Win32 读取实现，其余落盘、清理、格式化与多行输入框交互保持不变。

## 5. 前置小实测（构建第一步）

在编写正式集成代码前，先在真实 Windows + `superTer` + `agy` 环境确认两项运行时行为，结论回填至本文档附录并据此固化常量：

1. **WebView2 剪贴板读图验证**
   - 分别用系统截图（`Win+Shift+S`）、聊天软件截图（微信/QQ 等）以及浏览器右键「复制图片」写入剪贴板。
   - 在 `superTer` 中确认：
     - 终端格子按 `Ctrl+Shift+V` 调用 `navigator.clipboard.read()` 是否稳定拿到 `image/*` 且无权限弹窗。
     - 多行输入框 `<textarea>` 内按 `Ctrl+V` 与 `Ctrl+Shift+V` 是否稳定触发 `paste` 事件并在 `clipboardData.items` 中拿到图片文件（若 `Ctrl+Shift+V` 在 `<textarea>` 内未触发 `paste` 事件，则在 `composer` 的 `keydown` 显式接管 `Ctrl+Shift+V` 走 `navigator.clipboard.read()`）。
     - 浏览器「复制图片」时 `text/plain` 是否为空（若某些浏览器同时写入图片 URL 到 `text/plain`，据此决定是否补充识别规则）。
   - 若 WebView2 读图存在不可控的权限弹窗或格式缺失，立即切换读取层为方案二（Go `user32.dll` 直读剪贴板）。
2. **`agy` 路径粘贴识别附件验证**
   - 在真实 `agy` 格子中，经 `term.paste` 分别发送：
     - 不带末尾空格的单个 WSL 路径：`/mnt/c/.../clip-test.png`
     - 带末尾空格的单个 WSL 路径：`/mnt/c/.../clip-test.png `
     - 连续两次 `term.paste` 发送两张不同图片（测试所需最小间隔，如 `50ms` / `80ms` / `150ms`）
     - 单次 `term.paste` 发送“图片路径 + 文字”
   - 记录稳定触发 `agy` 图片附件卡片的精确格式与连续粘贴间隔，固化为前端常量。

## 6. 行为与设计细节

### 6.1 剪贴板读取与图文优先级（终端格子 `Ctrl+Shift+V`）

在 [main.ts](file:///mnt/d/project/superTer/frontend/src/main.ts) 的 `paste()` 中，将原有单行 `readText()` 升级为统一剪贴板分发（核心判定逻辑抽至独立纯模块，如 `frontend/src/clipboard-paste.ts`）：

1. **前置检查**：当前无焦点格子（`!focused`）或格子已不存在时直接返回；同时记录本次操作的目标 `paneId`（避免异步落盘期间焦点切换或格子关闭导致错贴）。
2. **读取顺序与图文优先级**：
   - 调用 `navigator.clipboard.read()` 获取 `ClipboardItem[]`。
   - **纯文本优先**：检查所有 item 中是否包含 `text/plain`；若存在且读取出的字符串长度 `> 0`，直接调用 `v.term.paste(text)` 并结束（保证复制代码、Excel 表格、富文本段落时一律粘贴文字）。
   - **图片匹配**：当 `text/plain` 不存在或为空字符串时，按优先级 `image/png` > `image/jpeg` > `image/webp` > `image/gif` > `image/bmp` 选取首个匹配的图片 `Blob`。
   - **前端体积校验**：检查 `0 < blob.size <= 20 * 1024 * 1024`（20 MB）。超过上限时通过 `toast('图片超过 20 MB 上限，未粘贴')` 提示并中止，避免超大 Base64 传输卡顿。
   - **落盘**：将 `Blob` 转为 Base64（采用 `FileReader.readAsDataURL` 或分块编码，避免大数组展开栈溢出），调用 `api.saveClipboardImage(mimeType, base64)`。
3. **异常与空态处理**：
   - 若 `navigator.clipboard.read()` 抛错（例如环境限制），降级调用 `navigator.clipboard.readText()`；读到非空文本则照常粘贴文本，若同样失败则通过 `toast` 提示原因。
   - 若剪贴板为空或只含无法识别的自定义格式，保持静默（与当前空剪贴板按 `Ctrl+Shift+V` 一致）。
   - 后端落盘返回错误时，通过 `toast('粘贴图片失败：' + errorText(err))` 提示。
4. **并发与生命周期保护**：
   - 异步落盘返回后，重新按发起时记录的 `paneId` 查询 `views.get(targetId)`；若目标格子已关闭，直接放弃注入。
   - 允许连续多次按 `Ctrl+Shift+V` 贴入多张图，每张独立生成唯一文件名，互不覆盖。

### 6.2 终端格子路径注入规则

后端成功返回 `SavedClipboardImage { winPath, wslPath, size }` 后，按目标格子模式注入：

- **`agy` 格子**：格式化 `wslPath`（是否保留末尾空格按第 5 节实测结论固化；默认候选为无末尾空格或与拖拽一致的单路径形式）并调用 `v.term.paste(formatted)`，**不发送回车**，让 `agy` 挂起图片附件后由用户继续输入或按回车发送。
- **干净 `cmd` 格子（`plain`）**：复用 [drop-paths.ts](file:///mnt/d/project/superTer/frontend/src/drop-paths.ts) 的 `formatDropped([winPath], 'plain')` 规则（路径含空格或 cmd 特殊字符时用双引号包裹并补一个空格）调用 `v.term.paste(formatted)`，**不发送回车**。

### 6.3 后端图片落盘与自动清理（`internal/clipimg` 与 `app.go`）

新增独立包 `internal/clipimg`，负责剪贴板图片校验、原子落盘与历史清理；在 [app.go](file:///mnt/d/project/superTer/app.go) 中暴露 Wails 绑定：

```go
type SavedImage struct {
    WinPath string `json:"winPath"`
    WSLPath string `json:"wslPath"`
    Size    int64  `json:"size"`
}
```

- **绑定方法**：`SaveClipboardImage(mimeType string, dataBase64 string) (clipimg.SavedImage, error)`
  - 先调用 `a.wait()` 等待启动初始化完成。
  - **大小与解码校验**：单张上限 `MaxImageBytes = 20 * 1024 * 1024`（20 MB）。先按 Base64 编码后长度做前置拦截（避免把恶意/异常大字符串完整解码进内存），再执行标准 Base64 解码，校验 `0 < len(raw) <= MaxImageBytes`。
  - **MIME 与内容魔数校验**：
    - 允许的 MIME 映射：`image/png` → `.png`、`image/jpeg` → `.jpg`、`image/webp` → `.webp`、`image/gif` → `.gif`、`image/bmp` → `.bmp`。
    - 先用 `http.DetectContentType(raw)` 检查实际字节魔数，确认为上述受支持图片类型之一；扩展名以实际检测结果为准（例如标注为 `image/png` 但实际为 JPEG 字节流时写 `.jpg`，避免 `agy` 因后缀与内容不符报错）。
  - **存储路径与文件名**：
    - 目录：`filepath.Join(paths.DataDir(), "clipboard")`（即 `%LOCALAPPDATA%\superTer\clipboard\`），保存前确保目录存在（`os.MkdirAll(..., 0o755)`）。
    - 文件名：`clip-YYYYMMDD-HHMMSS-mmm-<8位随机hex>.<ext>`（使用 `crypto/rand` 生成 4 字节随机数），纯 ASCII 无空格。
  - **原子落盘**：写入同目录 `.tmp-<随机hex>` 临时文件并关闭后，通过 `os.Rename` 原子重命名为最终文件名（失败时清理 `.tmp` 文件），防止 `agy` 读到写入中的半截图片。
  - **WSL 路径换算**：调用 `paths.WinToWSL(winPath)` 得到 `WSLPath`；若换算失败返回明确错误（不留下孤立文件或清理失败文件）。

- **启动自动清理**：
  - 在 `App.startup` 中异步启动一次 `clipimg.Cleanup(clipboardDir, now, 7*24*time.Hour, 200)`，不阻塞窗口启动。
  - 仅处理 `clipboardDir` 顶层普通文件（跳过子目录）：
    - 删除修改时间超过 1 小时的 `.tmp-*` 残留文件。
    - 对 `clip-*` 文件，先删除修改时间早于 **7 天** 的文件。
    - 剩余 `clip-*` 文件若超过 **200 张**，按修改时间从旧到新删除超出部分，保留最新 200 张。
  - 单文件删除失败时忽略并继续处理其余文件。

### 6.4 多行输入框（`Ctrl+Shift+I` / `composer.ts`）图片粘贴与提交

扩展 [composer.ts](file:///mnt/d/project/superTer/frontend/src/composer.ts) 与配套纯状态模型，让多行输入框支持粘贴、预览、暂存与提交剪贴板图片：

- **数据结构（草稿升级）**：
  - 每个格子的草稿由纯字符串升级为：
    ```ts
    type ComposerAttachment = {
      id: string
      winPath: string
      wslPath: string
      previewUrl: string // 前端 URL.createObjectURL(blob)
      name: string       // 文件名，如 clip-...png
      size: number
    }
    type ComposerDraft = {
      text: string
      attachments: ComposerAttachment[]
    }
    ```
  - 单格子草稿最多挂接 **10 张**图片（超限时 `toast` 提示）。
  - 生命周期管理：移除单张附件、发送成功清空草稿或对应格子退出（`paneClosed`）时，均调用 `URL.revokeObjectURL(att.previewUrl)` 释放浏览器对象 URL。按 `Esc` 或点击遮罩关闭弹窗时保留文字与全部附件草稿，下次打开继续显示。
- **输入框粘贴行为**：
  - 在 `<textarea>` 监听 `paste` 事件：
    - 若 `clipboardData.getData('text/plain')` 非空，放行浏览器默认文本粘贴。
    - 若 `text/plain` 为空且 `clipboardData.items` 包含受支持图片项（`item.kind === 'file'`），调用 `e.preventDefault()`，校验体积上限与数量上限后调用 `api.saveClipboardImage(...)`，成功后追加到当前草稿的 `attachments` 并刷新附件条。
  - 发送进行中（`this.sending === true`）忽略新的图片粘贴，避免提交竞态。
  - 若前置实测确认 `Ctrl+Shift+V` 在 `<textarea>` 中未触发原生 `paste` 事件，则在 `<textarea>` 的 `keydown` 捕获 `Ctrl+Shift+V` 并复用统一剪贴板读取函数补齐。
- **附件条界面**：
  - 位于 `<textarea>` 与底部按钮栏（`.composer-bar`）之间；当前无附件时隐藏，界面与现状保持一致。
  - 有附件时展示横向紧凑条（可横向滚动或换行），每项包含小尺寸缩略图、文件名悬浮提示（`title`）以及 `×` 删除按钮（支持点击移除，移除后焦点回到 `<textarea>`）。
  - 底部按钮栏交互：
    - **发送 / `Ctrl+Enter`**：只要正文 `text.trim()` 非空**或** `attachments.length > 0` 即可提交（支持只发图片）。
    - **存为指令**：指令面板用于保存可复用文字模板；点击「存为指令」时仅保存文本框中的文字。若文字为空且仅有图片附件，提示 `仅支持将文字内容存为指令`；若文字与图片共存，保存文字并正常提示 `已存为指令`。
- **提交顺序与发送链路**：
  - `Composer` 发送回调接收 `(paneId, text, attachments)`，按目标格子模式（`v.info.mode`）分流：
    - **`agy` 格子**：
      1. 依次对每张附件调用 `v.term.paste(formatImagePathForAgy(att.wslPath))`，相邻附件之间等待实测确定的间隔（如 `80ms`），每次等待后确认目标格子仍存活再继续。
      2. 若 `text` 非空，调用 `v.term.paste(text)` 写入正文。
      3. 等待 `SUBMIT_DELAY`（50ms）后确认格子存活，调用 `v.recordKey(true)` 并执行 `api.writePane(id, '\r')` 提交。
    - **干净 `cmd` 格子（`plain`）**：
      - 将附件 `winPath` 通过 `formatDropped(..., 'plain')` 格式化，若同时有正文则拼接在路径后，经现有 `sendPaneText` 发送并提交。
  - 发送期间锁定输入框、附件删除按钮与发送按钮；若发送中途失败，保留文字与全部附件草稿供用户重试。

## 7. 交给构建者决定

- 附件条与缩略图卡片的具体尺寸、圆角、间距与滚动样式（沿用现有 `#1a1a1a` / `#242424` 深色主题）。
- 前端纯逻辑模块的细粒度拆分方式（例如 `clipboard-paste.ts`、`composer-model.ts` 与 `send-text.ts` 扩展的模块边界和 Vitest 用例组织）。
- 前端 `Blob` 转 Base64 的具体实现方式（优先使用 `FileReader.readAsDataURL` 或分块编码以兼顾大图片性能）。
- `agy` 连续粘贴多张图片时的具体等待毫秒数及路径末尾空格策略（依据第 5 节前置实测结果确定）。
- 若第 5 节前置实测触发方案二读取层兜底，Go 侧 Win32 剪贴板读取文件的组织方式（`clipboard_windows.go` / `clipboard_other.go`）。

## 附录：前置实测记录（构建第一步填写）

> 构建启动后在真实 Windows + `superTer` + `agy` 环境下补充实测结论：
> - WebView2 `navigator.clipboard.read()`（截图 / 微信 / 浏览器复制图片）：待测
> - `<textarea>` 内 `Ctrl+V` 与 `Ctrl+Shift+V` 触发情况：待测
> - `agy` 对 `term.paste` 传入 WSL 图片路径的附件识别格式（末尾空格、连续粘贴间隔）：待测
