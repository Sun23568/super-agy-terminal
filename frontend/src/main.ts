import './style.css'
import {
  api,
  onEvent,
  type HistoryRecord,
  type Mode,
  type PaneAgyStatePayload,
  type PaneGitPayload,
  type PaneInfo,
  type PanePermissionPolicyPayload,
  type PaneRenamedPayload,
  type PaneRestartedPayload,
  type PermissionPolicy,
  type TerminalBackendInfo,
  type TerminalMode,
  type UpdateProgress,
  type UpdateStatus,
} from './api'
import { clearPaneInput } from './clear-input'
import { handleWorktreeMenuKey, shouldRefreshGitOnStatusTransition, worktreeLabel } from './git-branch'
import {
  PERMISSION_POLICIES,
  handlePermissionMenuKey,
  policyRequiresRestart,
  normalizePermissionPolicy,
  permissionPolicyMeta,
} from './permission-policy'
import { bindKeys, isModalAllowedAction, type Action } from './keys'
import { balance, insertPane, leaves, movePane, neighbor, removePane, setRatio, type Node, type Path, type Side } from './layout'
import { PaneView } from './pane-view'
import { HistoryPanel } from './history-panel'
import { DirPicker } from './dir-picker'
import { SnippetPalette } from './snippet-palette'
import { Composer } from './composer'
import { FileOpenSettings } from './file-open-settings'
import { UsageModal } from './usage-modal'
import { UpdateBanner, formatVersionLabel, type UpdateFlowState } from './update-banner'
import { UpdateModal } from './update-modal'
import { formatDropped } from './drop-paths'
import { pasteClipboardToPane } from './clipboard-paste'
import { FONT_DEFAULT } from './font'
import { sendPaneComposerMessage, sendPaneText } from './send-text'
import type { ComposerAttachment } from './composer-model'
import { STATUS_ENABLED, clearUnread, onTick, statusLabel, titleSummary } from './status'
import { TaskPanel } from './task-panel'
import { loadWorkspace, readLocal, restoreLayout, saveLocal, sessionKey, snapshotPane, type SavedPane, type Workspace } from './workspace'
import {
  normalizeTerminalMode,
  plainResumeToast,
  plainTerminalLabel,
  terminalModeLabel,
  terminalTooltip,
} from './terminal-mode'

const main = document.getElementById('main')!
const views = new Map<string, PaneView>()
const pending = new Map<string, string[]>() // data that arrived before the view existed
const pendingConv = new Map<string, string>()
const exitedEarly = new Set<string>() // pane:exit that arrived before the view existed
let root: Node | null = null
let focused: string | null = null
let zoomed: string | null = null
let palette: string[] = []
let appVer = 'dev'
let latestUpdate: UpdateStatus | null = null
let updateFlow: UpdateFlowState = { kind: 'idle' }
let dragging: string | null = null
let defaultTerminalMode: TerminalMode = 'powershell'
let terminalBackends: TerminalBackendInfo[] = []
let manualLayout = false
let restoring = false
let quitting = false
let starting = 0
let preservePrevious = false
const closing = new Set<string>()
const closed: SavedPane[] = []
const tasks = new TaskPanel(main, {
  jump: jumpTo,
  close: () => onAction('tasks'),
})

function syncTasks() {
  tasks.sync(leaves(root).map(id => views.get(id)!), focused)
}

function jumpTo(id: string) {
  if (!views.has(id)) return
  if (tasks.open && innerWidth <= 900) tasks.setOpen(false)
  if (history.open) history.hide()
  if (zoomed && zoomed !== id) {
    zoomed = id
    render()
  }
  focusPane(id)
  views.get(id)!.flash()
}

function balancePanes() {
  if (!root) return
  manualLayout = false
  zoomed = null
  root = balance(leaves(root), main.clientWidth, main.clientHeight)
  render()
  focusPane(focused)
}

function openConversation(convId: string) {
  return convId ? [...views.values()].find(p => p.info.convId === convId) : undefined
}

const history = new HistoryPanel(
  pick,
  () => focusPane(focused),
  (msg) => toast(msg),
  rec => !!openConversation(rec.convId),
)
document.body.append(history.el)
const dirPicker = new DirPicker(
  (dir, choice) => newPane('row', choice.mode, dir, choice.terminal),
  () => {
    main.inert = false
    focusPane(focused)
  },
  () => {
    main.inert = true
  },
)
document.body.append(dirPicker.el)
const snippetPalette = new SnippetPalette(
  (text, submit) => void sendFocused(text, submit),
  () => {
    main.inert = true
  },
  () => {
    main.inert = false
    focusPane(focused)
  },
)
document.body.append(snippetPalette.el)
const composer = new Composer({
  rectOf: (id) => views.get(id)?.el.getBoundingClientRect() ?? null,
  send: (id, text, attachments) => sendComposerMessage(id, text, attachments),
  toast: (msg, kind) => toast(msg, kind),
  onOpen: () => {
    main.inert = true
  },
  onClose: () => {
    main.inert = false
    focusPane(focused)
  },
})
document.body.append(composer.el)
const fileOpenSettings = new FileOpenSettings(
  () => {
    main.inert = true
  },
  () => {
    main.inert = false
    focusPane(focused)
  },
)
document.body.append(fileOpenSettings.el)
const usageModal = new UsageModal(
  () => {
    main.inert = true
  },
  () => {
    main.inert = false
    focusPane(focused)
  },
)
document.body.append(usageModal.el)

const updateBanner = new UpdateBanner({
  onOpenCenter: () => openUpdateModal(),
  onDownload: () => downloadPendingUpdate(),
  onApply: () => applyPendingUpdate(),
})
document.body.append(updateBanner.el)

const updateModal = new UpdateModal({
  onOpen: () => {
    main.inert = true
    updateBanner.sync(updateFlow, true)
  },
  onClose: () => {
    main.inert = false
    updateBanner.sync(updateFlow, false)
    focusPane(focused)
  },
  onCheck: () => checkForUpdate(true),
  onDownload: () => downloadPendingUpdate(),
  onApply: () => applyPendingUpdate(),
  onSkip: (ver) => skipUpdate(ver),
  onOpenReleases: (url) => openReleasesPage(url),
  onSaveProxy: (proxy) => saveUpdateProxy(proxy),
  loadMeta: () => api.getUpdateMeta(),
})
document.body.append(updateModal.el)

// ---------- rendering ----------

function renderEmptyHint(): HTMLElement {
  const wrap = document.createElement('div')
  wrap.className = 'empty-hint'

  const card = document.createElement('div')
  card.className = 'empty-card'

  const modeRow = document.createElement('div')
  modeRow.className = 'empty-mode-row'
  const modeLabel = document.createElement('span')
  modeLabel.className = 'empty-mode-label'
  modeLabel.textContent = '当前终端模式'
  const seg = document.createElement('div')
  seg.className = 'dir-picker-tabs'
  for (const mode of ['powershell', 'wsl'] as TerminalMode[]) {
    const btn = document.createElement('button')
    btn.type = 'button'
    btn.className = mode === defaultTerminalMode ? 'dir-picker-tab active' : 'dir-picker-tab'
    btn.textContent = terminalModeLabel(mode)
    btn.title = terminalTooltip(mode, terminalBackends)
    btn.onclick = () => void switchDefaultTerminalMode(mode)
    seg.append(btn)
  }
  modeRow.append(modeLabel, seg)

  const activeBackend = terminalBackends.find((b) => b.kind === defaultTerminalMode)
  if (activeBackend?.unavailableReason || activeBackend?.agyError) {
    const warn = document.createElement('div')
    warn.className = 'empty-warn'
    warn.textContent = activeBackend.unavailableReason || activeBackend.agyError || ''
    card.append(modeRow, warn)
  } else {
    card.append(modeRow)
  }

  const actions = document.createElement('div')
  actions.className = 'empty-actions'
  const mkBtn = (label: string, primary: boolean, onClick: () => void) => {
    const b = document.createElement('button')
    b.type = 'button'
    b.className = primary ? 'dir-picker-btn primary' : 'dir-picker-btn'
    b.textContent = label
    b.onclick = onClick
    return b
  }
  const workspace = mkBtn('工作区 ▾', false, () => {
    const rect = workspace.getBoundingClientRect()
    showWorkspaceMenu(rect.left, rect.bottom + 3)
  })
  actions.append(
    mkBtn(`新建 ${terminalModeLabel(defaultTerminalMode)} agy (Ctrl+Shift+D)`, true, () => void newPane('row', 'agy')),
    mkBtn(`新建${plainTerminalLabel(defaultTerminalMode)} (Ctrl+Shift+N)`, false, () => void newPane('row', 'plain')),
    mkBtn('选择目录新建 (Ctrl+Shift+O)', false, () => {
      if (history.open) history.hide()
      dirPicker.show('recent', { purpose: 'new', defaultTerminal: defaultTerminalMode, defaultPaneMode: 'agy' })
    }),
    mkBtn('打开历史 (Ctrl+Shift+H)', false, () => history.toggle()),
    workspace,
  )

  const tip = document.createElement('div')
  tip.className = 'empty-subhint'
  tip.textContent = terminalTooltip(defaultTerminalMode, terminalBackends)

  card.append(actions, tip)
  wrap.append(card)
  return wrap
}

function render() {
  main.replaceChildren()
  if (!root) {
    main.append(renderEmptyHint())
    return
  }
  if (zoomed && views.has(zoomed)) {
    const v = views.get(zoomed)!
    v.el.style.flex = ''
    main.append(v.el)
    v.setZoomed(true)
    v.attach()
    return
  }
  main.append(build(root, []))
  for (const v of views.values()) {
    v.setZoomed(false)
    v.attach()
  }
}

function build(n: Node, path: Path): HTMLElement {
  if (n.kind === 'leaf') {
    const el = views.get(n.paneId)!.el
    el.style.flex = ''
    return el
  }
  const box = document.createElement('div')
  box.className = `split ${n.dir}`
  const a = build(n.a, [...path, 'a'])
  const b = build(n.b, [...path, 'b'])
  a.style.flex = `${n.ratio} 1 0`
  b.style.flex = `${1 - n.ratio} 1 0`
  const gutter = document.createElement('div')
  gutter.className = 'gutter'
  gutter.addEventListener('mousedown', (e) => startResize(e, box, n.dir, path, n.ratio, a, b))
  box.append(a, gutter, b)
  return box
}

function startResize(e: MouseEvent, box: HTMLElement, dir: 'row' | 'col', path: Path, initial: number, a: HTMLElement, b: HTMLElement) {
  e.preventDefault()
  document.body.classList.add(dir === 'row' ? 'resizing-row' : 'resizing-col')
  const rect = box.getBoundingClientRect()
  let ratio = initial
  let moved = false
  const move = (ev: MouseEvent) => {
    moved = true
    ratio = dir === 'row' ? (ev.clientX - rect.left) / rect.width : (ev.clientY - rect.top) / rect.height
    ratio = Math.min(0.9, Math.max(0.1, ratio))
    a.style.flex = `${ratio} 1 0`
    b.style.flex = `${1 - ratio} 1 0`
  }
  const up = () => {
    window.removeEventListener('mousemove', move)
    window.removeEventListener('mouseup', up)
    document.body.classList.remove('resizing-row', 'resizing-col')
    if (moved && root && box.isConnected) {
      root = setRatio(root, path, ratio)
      manualLayout = true
    }
  }
  window.addEventListener('mousemove', move)
  window.addEventListener('mouseup', up)
}

// ---------- panes ----------

function focusPane(id: string | null) {
  if (!id || !views.has(id)) id = leaves(root)[0] ?? null
  focused = id
  for (const [pid, v] of views) v.setFocused(pid === id)
  if (id && !history.open && !anyModalOpen()) views.get(id)!.focus()
  clearFocusedUnread()
  syncTasks()
  if (id) api.refreshGit(id).catch(() => {})
}

// ---------- status lights ----------

let lastTitle = 'superTer'

function refreshTitle() {
  if (!STATUS_ENABLED) return
  const t = titleSummary([...views.values()].filter((v) => v.info.mode === 'agy').map((v) => v.status))
  if (t === lastTitle) return
  lastTitle = t
  window.runtime.WindowSetTitle(t)
}

/** Unread clears once the window is in the foreground and the pane has focus. */
function clearFocusedUnread() {
  if (!STATUS_ENABLED || !focused || !document.hasFocus()) return
  const v = views.get(focused)
  if (v) v.setStatus(clearUnread(v.status))
  refreshTitle()
}

function tickStatus() {
  const now = Date.now()
  const windowActive = document.hasFocus()
  let notified = false
  for (const v of views.values()) {
    const prevStatus = v.status.status
    const { state, notify } = onTick(v.status, {
      now,
      mode: v.info.mode,
      focused: v.id === focused,
      windowActive,
      screenText: () => v.screenText(),
      signal: v.turnSignal(now),
    })
    if (state !== v.status) {
      v.setStatus(state)
      if (shouldRefreshGitOnStatusTransition(prevStatus, state.status)) {
        api.refreshGit(v.id).catch(() => {})
      }
    }
    v.renderClock(now)
    if (notify) {
      notified = true
      v.flash()
    }
  }
  syncTasks()
  if (notified && !windowActive) api.flashTaskbar().catch(() => {})
  refreshTitle()
}

if (STATUS_ENABLED) {
  setInterval(tickStatus, 500)
  window.addEventListener('focus', clearFocusedUnread)
}
window.addEventListener('focus', () => {
  if (focused) api.refreshGit(focused).catch(() => {})
})

function addView(info: PaneInfo, dir: 'row' | 'col' | 'auto', saved?: SavedPane): PaneView | undefined {
  if (views.has(info.id)) return views.get(info.id)
  const earlyConv = pendingConv.get(info.id)
  if (earlyConv) {
    info = { ...info, convId: earlyConv }
    pendingConv.delete(info.id)
  }
  if (exitedEarly.delete(info.id)) {
    // The process ended before the backend call returned; never mount a dead pane.
    pending.delete(info.id)
    toast(`格子「${info.name}」启动后立即退出了`)
    return
  }
  const v = new PaneView(info, {
    onFocus: (id) => {
      if (focused !== id) focusPane(id)
    },
    onContextMenu: showMenu,
    onBranchClick: (id, anchor) => void showWorktreeMenu(id, anchor),
    onDirClick: (id) => openChangeDirPicker(id, false),
    onPermissionClick: (id, anchor) => showPermissionMenu(id, anchor),
    onResumeClick: (id) => void resumePane(id),
    onUsageClick: () => openUsageModal(info.id),
    onToast: (msg) => toast(msg),
    getTerminalBackends: () => terminalBackends,
  })
  setupDrag(v)
  views.set(info.id, v)
  composer.bindDraft(info.id, info.convId ? sessionKey(info) : saved?.key ?? sessionKey(info))
  if (saved) v.setFontSize(saved.fontSize)
  for (const chunk of pending.get(info.id) ?? []) v.write(chunk)
  pending.delete(info.id)
  zoomed = null
  root = insertPane(root, info.id, main.clientWidth, main.clientHeight, manualLayout, focused, dir)
  if (!restoring) {
    render()
    focusPane(info.id)
  }
  return v
}

function currentDir(): string {
  return (focused && views.get(focused)?.info.dir) || ''
}

function currentSize() {
  return (focused && views.get(focused)?.size()) || { cols: 80, rows: 24 }
}

async function switchDefaultTerminalMode(mode: TerminalMode) {
  try {
    const cfg = await api.setDefaultTerminalMode(mode)
    defaultTerminalMode = normalizeTerminalMode(cfg.defaultMode)
    terminalBackends = cfg.backends ?? []
    if (!root) render()
    toast(`默认终端模式已切换为 ${terminalModeLabel(defaultTerminalMode)}`, 'info')
  } catch (err) {
    toast(`切换终端模式失败：${errorText(err)}`)
  }
}

async function newPane(dir: 'row' | 'col' | 'auto', mode: Mode, cwd = currentDir(), terminal: TerminalMode = defaultTerminalMode) {
  if (restoring || quitting) return
  starting++
  try {
    const { cols, rows } = currentSize()
    const info = await api.createPaneWithTerminal(cwd, mode, terminal, cols, rows)
    addView(info, dir)
  } catch (err) {
    toast(`新建格子失败：${errorText(err)}`)
    if (!root) render()
  } finally {
    starting--
  }
}

async function pick(rec: HistoryRecord) {
  if (restoring || quitting) return
  starting++
  try {
    const existing = openConversation(rec.convId)
    if (existing && !existing.agyExited) return jumpTo(existing.id)
    const { cols, rows } = currentSize()
    const res = await api.restoreFromHistory(rec.key, cols, rows)
    if (res.focusExisting || views.has(res.pane.id)) jumpTo(res.pane.id)
    else addView(res.pane, 'auto')
  } catch (err) {
    toast(`恢复失败：${errorText(err)}`)
  } finally {
    starting--
  }
}

function needsGuard(v: PaneView) {
  const { status, armed } = v.status
  return v.commandRunning || status === 'approval' || status === 'waiting' || (armed && (status === 'running' || status === 'quiet'))
}

function confirmInterrupt(v: PaneView, action: string): boolean {
  if (!needsGuard(v) && !composer.hasDraft(v.id)) return true
  const detail = [needsGuard(v) ? statusLabel(v.status) : '', composer.hasDraft(v.id) ? '有未发送草稿' : ''].filter(Boolean)
  return window.confirm(`「${v.info.name}」${detail.join('，')}。\n${action}会中断当前终端进程，确定继续？`)
}

function closePane(id: string | null) {
  if (!id || closing.has(id) || restoring || quitting) return
  const v = views.get(id)
  if (!v || !confirmInterrupt(v, '关闭窗格')) return
  closing.add(id)
  v.titlebar.classList.add('closing')
  api.closePane(id).catch(err => {
    if (errorText(err).includes('no such pane') && views.has(id)) return onExit(id)
    closing.delete(id)
    v.titlebar.classList.remove('closing')
    if (views.has(id)) toast(`关闭失败：${errorText(err)}`)
  })
}

function onExit(id: string) {
  const v = views.get(id)
  if (!v) {
    exitedEarly.add(id)
    return
  }
  const requested = closing.delete(id)
  if (!quitting) {
    closed.push(snapshotPane(v.info, v.fontSize, composer.draftKey(id)))
    if (closed.length > 10) closed.shift()
    if (!requested) {
      toast(`「${v.info.name}」终端已退出，按 Ctrl+Shift+T 重新打开`)
      if (!document.hasFocus()) api.flashTaskbar().catch(() => {})
    }
  }
  composer.paneClosed(id)
  if (wtMenuPaneId === id) hideWtMenu()
  if (permMenuPaneId === id) hidePermMenu()
  const next = root ? neighbor(root, id, 'left') ?? neighbor(root, id, 'up') ?? neighbor(root, id, 'right') ?? neighbor(root, id, 'down') : null
  v.dispose()
  views.delete(id)
  pending.delete(id)
  if (root) root = removePane(root, id)
  if (zoomed === id) zoomed = null
  if (views.size < 2) manualLayout = false
  if (history.open) void history.refresh()
  if (quitting || restoring) return
  render()
  focusPane(focused === id ? next : focused)
}

// ---------- drag to move ----------

function sideOf(el: HTMLElement, x: number, y: number): Side {
  const r = el.getBoundingClientRect()
  const dx = (x - r.left) / r.width
  const dy = (y - r.top) / r.height
  const d = { left: dx, right: 1 - dx, top: dy, bottom: 1 - dy }
  return (Object.keys(d) as Side[]).reduce((a, b) => (d[a] <= d[b] ? a : b))
}

function setupDrag(v: PaneView) {
  v.titlebar.addEventListener('dragstart', (e) => {
    dragging = v.id
    e.dataTransfer?.setData('text/plain', v.id)
  })
  v.titlebar.addEventListener('dragend', () => {
    dragging = null
    clearDrop()
  })
  v.el.addEventListener('dragover', (e) => {
    if (!dragging || dragging === v.id) return
    e.preventDefault()
    clearDrop()
    v.el.dataset.drop = sideOf(v.el, e.clientX, e.clientY)
  })
  v.el.addEventListener('dragleave', () => delete v.el.dataset.drop)
  v.el.addEventListener('drop', (e) => {
    e.preventDefault()
    const src = dragging
    clearDrop()
    if (!src || !root || src === v.id) return
    root = movePane(root, src, v.id, sideOf(v.el, e.clientX, e.clientY))
    manualLayout = true
    render()
    focusPane(src)
  })
}

function clearDrop() {
  for (const v of views.values()) delete v.el.dataset.drop
}

// ---------- file drop ----------

function anyModalOpen(): boolean {
  return dirPicker.open || snippetPalette.open || composer.open || fileOpenSettings.open || usageModal.open || updateModal.open || restoring || quitting
}

function isFileDrag(e: DragEvent): boolean {
  return Boolean(e.dataTransfer?.types.includes('Files'))
}

function dropTargetPaneId(x: number, y: number): string | null {
  const el = document.elementFromPoint(x, y)?.closest<HTMLElement>('.pane')
  const id = el?.dataset.paneId
  if (id && views.has(id)) return id
  return focused && views.has(focused) ? focused : null
}

function clearFileDrop() {
  for (const v of views.values()) v.el.classList.remove('drop-file')
}

main.addEventListener('dragover', (e) => {
  if (!isFileDrag(e)) return
  e.preventDefault()
  if (anyModalOpen()) {
    clearFileDrop()
    return
  }
  const targetId = dropTargetPaneId(e.clientX, e.clientY)
  for (const [id, v] of views) {
    v.el.classList.toggle('drop-file', id === targetId)
  }
})

main.addEventListener('dragleave', (e) => {
  if (!isFileDrag(e)) return
  if (e.relatedTarget instanceof globalThis.Node && main.contains(e.relatedTarget)) return
  clearFileDrop()
})

main.addEventListener('drop', (e) => {
  if (!isFileDrag(e)) return
  e.preventDefault()
  clearFileDrop()
})

window.runtime.OnFileDrop((x: number, y: number, paths: string[]) => {
  clearFileDrop()
  if (anyModalOpen() || !paths || paths.length === 0) return
  const id = dropTargetPaneId(x, y)
  if (!id) return
  const v = views.get(id)
  if (!v) return
  focusPane(id)
  v.term.paste(formatDropped(paths, v.info.mode, normalizeTerminalMode(v.info.terminal)))
}, false)

// ---------- context menu ----------

const menu = document.createElement('div')
menu.className = 'menu hidden'
document.body.append(menu)
const wtMenu = document.createElement('div')
wtMenu.className = 'menu wt-menu hidden'
document.body.append(wtMenu)
let wtMenuPaneId: string | null = null
let wtMenuReq = 0

const permMenu = document.createElement('div')
permMenu.className = 'menu perm-menu hidden'
document.body.append(permMenu)
let permMenuPaneId: string | null = null

function hideWtMenu() {
  wtMenuReq++
  wtMenuPaneId = null
  wtMenu.classList.add('hidden')
}

function hidePermMenu() {
  permMenuPaneId = null
  permMenu.classList.add('hidden')
}

window.addEventListener('mousedown', (e) => {
  const target = e.target as globalThis.Node
  if (!menu.contains(target)) menu.classList.add('hidden')
  if (!wtMenu.contains(target)) hideWtMenu()
  if (!permMenu.contains(target)) hidePermMenu()
})
window.addEventListener('contextmenu', (e) => e.preventDefault())

async function showWorktreeMenu(id: string, anchor: HTMLElement) {
  menu.classList.add('hidden')
  hidePermMenu()
  if (wtMenuPaneId === id && !wtMenu.classList.contains('hidden')) {
    hideWtMenu()
    return
  }
  const reqId = ++wtMenuReq
  let list
  try {
    list = await api.listGitWorktrees(id)
  } catch (err) {
    if (reqId !== wtMenuReq) return
    toast(`读取 worktree 列表失败：${errorText(err)}`)
    api.refreshGit(id).catch(() => {})
    return
  }
  if (reqId !== wtMenuReq || !views.has(id)) return
  if (!list || list.items.length === 0) {
    hideWtMenu()
    api.refreshGit(id).catch(() => {})
    return
  }

  const hint = document.createElement('div')
  hint.className = 'menu-hint'
  hint.textContent = '仅跟踪分支 · 切换工作目录用 Ctrl+Shift+G'
  wtMenu.replaceChildren(hint)
  const addRow = (checked: boolean, label: string, right: string, title: string, onPick: () => void) => {
    const el = document.createElement('div')
    el.className = checked ? 'menu-item wt-item active' : 'menu-item wt-item'
    el.title = title
    const checkEl = document.createElement('span')
    checkEl.className = 'wt-check'
    checkEl.textContent = checked ? '✓' : ''
    const labelEl = document.createElement('span')
    labelEl.className = 'wt-label'
    labelEl.textContent = label
    const branchEl = document.createElement('span')
    branchEl.className = 'wt-branch'
    branchEl.textContent = right
    el.append(checkEl, labelEl, branchEl)
    el.onclick = () => {
      hideWtMenu()
      onPick()
    }
    wtMenu.append(el)
  }

  if (list.canAuto) {
    addRow(list.mode === 'auto', '自动跟踪', '对话联动', '自动跟踪该格子对话当前操作的 worktree', () => {
      api.selectGitWorktree(id, '').catch((err) => toast(`恢复自动跟踪失败：${errorText(err)}`))
      if (focused) views.get(focused)?.focus()
    })
    const sep = document.createElement('div')
    sep.className = 'menu-sep'
    wtMenu.append(sep)
  }

  for (const item of list.items) {
    const checked = list.mode === 'manual' ? item.active : !list.canAuto && item.active
    addRow(checked, worktreeLabel(item), item.branch || 'detached', item.path, () => {
      api.selectGitWorktree(id, item.gitDir).catch((err) => toast(`调整分支跟踪失败：${errorText(err)}`))
      if (focused) views.get(focused)?.focus()
    })
  }

  wtMenuPaneId = id
  wtMenu.classList.remove('hidden')
  const rect = anchor.getBoundingClientRect()
  const w = Math.max(240, wtMenu.offsetWidth + 8)
  const h = Math.max(80, wtMenu.offsetHeight + 8)
  wtMenu.style.left = `${Math.max(4, Math.min(rect.left, window.innerWidth - w))}px`
  wtMenu.style.top = `${Math.max(4, Math.min(rect.bottom + 2, window.innerHeight - h))}px`
}

function showPermissionMenu(id: string, anchor: HTMLElement) {
  menu.classList.add('hidden')
  hideWtMenu()
  if (permMenuPaneId === id && !permMenu.classList.contains('hidden')) {
    hidePermMenu()
    return
  }
  const v = views.get(id)
  if (!v?.info.permissionPolicy) {
    hidePermMenu()
    return
  }
  const current = normalizePermissionPolicy(v.info.permissionPolicy)
  permMenu.replaceChildren()
  for (const item of PERMISSION_POLICIES) {
    const active = item.value === current
    const el = document.createElement('div')
    el.className = active ? 'menu-item perm-item active selected' : 'menu-item perm-item'
    el.title = item.description
    const checkEl = document.createElement('span')
    checkEl.className = 'wt-check'
    checkEl.textContent = active ? '✓' : ''
    const dotEl = document.createElement('span')
    dotEl.className = `perm-dot ${item.badgeClass}`
    const bodyEl = document.createElement('div')
    bodyEl.className = 'perm-item-body'
    const labelEl = document.createElement('span')
    labelEl.className = 'perm-item-label'
    labelEl.textContent = item.label
    const descEl = document.createElement('span')
    descEl.className = 'perm-item-desc'
    descEl.textContent = item.description
    bodyEl.append(labelEl, descEl)
    el.append(checkEl, dotEl, bodyEl)
    el.onclick = () => {
      hidePermMenu()
      void setPanePermission(id, item.value)
      if (focused) views.get(focused)?.focus()
    }
    permMenu.append(el)
  }

  permMenuPaneId = id
  permMenu.classList.remove('hidden')
  const rect = anchor.getBoundingClientRect()
  const w = Math.max(250, permMenu.offsetWidth + 8)
  const h = Math.max(120, permMenu.offsetHeight + 8)
  permMenu.style.left = `${Math.max(4, Math.min(rect.right - w, window.innerWidth - w))}px`
  permMenu.style.top = `${Math.max(4, Math.min(rect.bottom + 2, window.innerHeight - h))}px`
}

async function setPanePermission(id: string, policy: PermissionPolicy) {
  const v = views.get(id)
  if (!v?.info.permissionPolicy || v.info.permissionPolicy === policy) return
  if (policyRequiresRestart(v.info.permissionPolicy, policy)) {
    const warning = policy === 'allow_all' ? '将自动通过所有操作，包括高风险命令。' : '将退出默认通过模式。'
    if (!window.confirm(`「${v.info.name}」${warning}\n切换会中断当前进程并重新进入对话，确定继续？`)) return
  }
  try {
    const { cols, rows } = v.size()
    const res = await api.setPanePermissionPolicy(id, policy, cols, rows)
    const meta = permissionPolicyMeta(res.policy)
    v.setPermissionPolicy(meta.value)
    if (focused === id) views.get(id)?.focus()
    const suffix = res.restarted ? '（已原地重进对话）' : ''
    toast(`格子「${v.info.name}」权限标准已切换为：${meta.label}${suffix}`, 'info')
  } catch (err) {
    toast(`切换权限标准失败：${errorText(err)}`)
  }
}

function choosePermission() {
  if (!focused || !views.has(focused)) {
    toast('没有打开的格子')
    return
  }
  const v = views.get(focused)!
  if (!v.info.permissionPolicy) {
    toast('权限标准仅适用于 WSL 的 agy 窗格', 'info')
    return
  }
  showPermissionMenu(focused, v.permissionAnchor)
}

function menuItem(label: string, key: string, run: () => void, disabled = false) {
  const button = document.createElement('button')
  button.className = 'menu-item'
  button.disabled = disabled
  const name = document.createElement('span')
  name.textContent = label
  const hint = document.createElement('kbd')
  hint.textContent = key
  button.append(name, hint)
  button.onclick = () => {
    menu.classList.add('hidden')
    run()
  }
  menu.append(button)
}

function menuSeparator() {
  const line = document.createElement('div')
  line.className = 'menu-sep'
  menu.append(line)
}

function positionMenu(x: number, y: number) {
  menu.classList.remove('hidden')
  menu.scrollTop = 0
  menu.style.left = Math.max(4, Math.min(x, innerWidth - menu.offsetWidth - 6)) + 'px'
  menu.style.top = Math.max(4, Math.min(y, innerHeight - menu.offsetHeight - 6)) + 'px'
}

function showMenu(id: string, x: number, y: number, page: 'main' | 'terminal' | 'tools' = 'main') {
  if (anyModalOpen() || !views.has(id)) return
  hideWtMenu()
  hidePermMenu()
  focusPane(id)
  const v = views.get(id)!
  menu.replaceChildren()
  const back = () => showMenu(id, x, y)
  if (page === 'terminal') {
    menuItem('‹ 返回', '', back)
    for (const mode of ['powershell', 'wsl'] as const) {
      menuSeparator()
      menuItem(`新建 ${terminalModeLabel(mode)} agy`, '', () => newPane('auto', 'agy', currentDir(), mode))
      menuItem(`新建${plainTerminalLabel(mode)}`, '', () => newPane('auto', 'plain', currentDir(), mode))
      menuItem(`设为默认 · ${terminalModeLabel(mode)}`, mode === defaultTerminalMode ? '✓' : '',
        () => switchDefaultTerminalMode(mode), mode === defaultTerminalMode)
    }
  } else if (page === 'tools') {
    menuItem('‹ 返回', '', back)
    menuSeparator()
    menuItem('改名', '双击名字', () => v.startRename())
    menuItem('清空输入框', 'Ctrl+Shift+Backspace', () => clearPane(id))
    menuItem('恢复默认字号', 'Ctrl+Shift+0', () => v.setFontSize(FONT_DEFAULT))
    const swatches = document.createElement('div')
    swatches.className = 'swatches'
    for (const color of palette) {
      const swatch = document.createElement('span')
      swatch.style.background = color
      swatch.title = '切换窗格颜色'
      swatch.onclick = async () => {
        menu.classList.add('hidden')
        try {
          await api.setPaneColor(id, color)
          v.update({ color })
        } catch (err) {
          toast(errorText(err))
        }
      }
      swatches.append(swatch)
    }
    menu.append(swatches)
    menuSeparator()
    menuItem('打开方式设置', 'Ctrl+Shift+,', openFileOpenSettings)
    menuItem('版本与更新', formatVersionLabel(appVer), openUpdateModal)
  } else {
    const label = terminalModeLabel(defaultTerminalMode)
    menuItem(`向右切分 · ${label} agy`, 'Ctrl+Shift+D', () => newPane('row', 'agy'))
    menuItem(`向下切分 · ${label} agy`, 'Ctrl+Shift+E', () => newPane('col', 'agy'))
    menuItem('选择目录新建', 'Ctrl+Shift+O', () => onAction('openDir'))
    menuItem('新建其他终端与默认模式', '›', () => showMenu(id, x, y, 'terminal'))
    menuSeparator()
    menuItem('更改工作目录', 'Ctrl+Shift+G', () => openChangeDirPicker(id, false))
    if (v.info.mode === 'agy') menuItem('重新进入对话', 'Ctrl+Shift+R', () => resumePane(id))
    if (v.info.permissionPolicy) menuItem('权限标准', 'Ctrl+Shift+M', choosePermission)
    menuItem('多行输入', 'Ctrl+Shift+I', openComposer)
    menuItem('指令面板', 'Ctrl+Shift+P', openPalette)
    menuItem('查看用量', 'Ctrl+Shift+U', openUsageModal)
    menuSeparator()
    menuItem(zoomed ? '退出专注' : '专注', 'Ctrl+Shift+Enter', toggleZoom)
    menuItem('任务与工作区', '›', () => showWorkspaceMenu(x, y, back))
    menuItem('改名、颜色与设置', '›', () => showMenu(id, x, y, 'tools'))
    menuItem('关闭窗格', 'Ctrl+Shift+W', () => closePane(id))
  }
  positionMenu(x, y)
}

function showWorkspaceMenu(x: number, y: number, back?: () => void) {
  if (anyModalOpen()) return
  if (history.open) history.hide()
  menu.replaceChildren()
  if (back) {
    menuItem('‹ 返回', '', back)
    menuSeparator()
    menuItem(tasks.open ? '收起任务列表' : '展开任务列表', 'Ctrl+Shift+B', () => onAction('tasks'))
    menuItem('下一个待处理任务', 'Ctrl+Shift+J', () => onAction('nextPending'), !tasks.pending.length)
    menuItem('历史对话', 'Ctrl+Shift+H', () => onAction('history'))
    menuItem('均分窗格', 'Ctrl+Shift+L', () => onAction('balance'), views.size < 2)
  }
  menuItem('撤销关闭', 'Ctrl+Shift+T', () => onAction('undoClose'), !closed.length)
  menuSeparator()
  const saved = loadWorkspace('saved')
  const previous = loadWorkspace('previous')
  const auto = readLocal('autoRestore') === true
  menuItem('保存当前工作区', views.size + ' 个窗格', () => {
    if (saveWorkspace('saved')) toast('工作区已保存', 'info')
    else toast('工作区保存失败')
  }, !root)
  menuItem('恢复已保存工作区', saved ? saved.panes.length + ' 个窗格' : '暂无', () => {
    if (saved) void restoreWorkspace(saved)
  }, !saved)
  menuItem('恢复上次退出时的工作区', previous ? previous.panes.length + ' 个窗格' : '暂无', () => {
    if (previous) void restoreWorkspace(previous)
  }, !previous)
  menuSeparator()
  menuItem('启动时自动恢复上次工作区', auto ? '已开启 ✓' : '已关闭', () => {
    if (!saveLocal('autoRestore', !auto)) toast('偏好保存失败')
    else toast(auto ? '已关闭自动恢复' : '启动时将自动恢复上次工作区', 'info')
    focusPane(focused)
  })
  positionMenu(x, y)
}

// ---------- workspace ----------

function saveWorkspace(slot: 'previous' | 'saved'): boolean {
  if (!composer.flushDraft()) return false
  if (!root) return preservePrevious || saveLocal(slot, null)
  const panes = leaves(root).map(id => {
    const v = views.get(id)!
    return snapshotPane(v.info, v.fontSize, composer.draftKey(id))
  })
  return saveLocal(slot, { root, panes, focused, zoomed, manual: manualLayout, sidebar: tasks.open } satisfies Workspace)
}

async function reopen(pane: SavedPane): Promise<PaneView> {
  const existing = openConversation(pane.convId) ?? [...views.values()].find(v => composer.draftKey(v.id) === pane.key)
  if (existing) {
    if (existing.fontSize !== pane.fontSize) existing.setFontSize(pane.fontSize)
    return existing
  }
  const { cols, rows } = currentSize()
  let info: PaneInfo
  if (pane.convId) {
    const result = await api.restoreFromHistory(pane.convId, cols, rows)
    info = result.pane
  } else {
    if (pane.dir) await api.validateDir(pane.dir)
    info = await api.createPaneWithTerminal(pane.dir, pane.mode, normalizeTerminalMode(pane.terminal), cols, rows)
  }
  const view = addView(info, 'auto', pane)
  if (!view) throw new Error('终端启动后已退出')
  if (!pane.convId) {
    try {
      if (info.name !== pane.name) {
        await api.renamePane(info.id, pane.name)
        view.update({ name: pane.name })
      }
      if (info.color !== pane.color) {
        await api.setPaneColor(info.id, pane.color)
        view.update({ color: pane.color })
      }
    } catch (err) {
      toast('恢复窗格外观失败：' + errorText(err))
    }
  }
  return view
}

async function undoClose() {
  const pane = closed.at(-1)
  if (!pane || restoring) return
  restoring = true
  const previousZoom = zoomed
  try {
    const v = await reopen(pane)
    const index = closed.indexOf(pane)
    if (index >= 0) closed.splice(index, 1)
    focused = v.id
    if (previousZoom) zoomed = v.id
  } catch (err) {
    toast('撤销关闭失败：' + errorText(err))
  } finally {
    restoring = false
    render()
    focusPane(focused)
  }
}

async function restoreWorkspace(workspace: Workspace) {
  if (restoring || quitting) return
  if (starting || closing.size) return toast('请等窗格启动或关闭后再恢复工作区', 'info')
  restoring = true
  main.inert = true
  const ids = new Map<string, string>()
  const failures: string[] = []
  const progress = document.createElement('div')
  progress.className = 'toast info'
  document.body.append(progress)
  try {
    for (const pane of workspace.panes) {
      progress.textContent = `正在恢复工作区 · ${ids.size + failures.length + 1}/${workspace.panes.length}`
      try {
        const v = await reopen(pane)
        if (![...ids.values()].includes(v.id)) ids.set(pane.id, v.id)
      } catch (err) {
        failures.push(`${pane.name}（${errorText(err)}）`)
      }
    }
    for (const [oldId, id] of ids) if (!views.has(id)) ids.delete(oldId)
    const layout = restoreLayout(workspace.root, ids)
    preservePrevious = !layout && !root
    if (layout) {
      tasks.setOpen(workspace.sidebar)
      manualLayout = workspace.manual
      root = layout
      // Preserve other terminals the user has opened since this snapshot.
      const restored = new Set(ids.values())
      for (const id of views.keys()) {
        if (!restored.has(id)) root = insertPane(root, id, main.clientWidth, main.clientHeight, true, null, 'auto')
      }
      focused = ids.get(workspace.focused ?? '') ?? leaves(root)[0]
      zoomed = ids.get(workspace.zoomed ?? '') ?? null
    }
    if (failures.length) toast('以下窗格恢复失败：' + failures.join('、'))
  } finally {
    progress.remove()
    restoring = false
    main.inert = false
    render()
    focusPane(focused)
  }
}

function prepareQuit(action: string): boolean {
  if (restoring || starting || closing.size) {
    toast('正在处理窗格，请稍后再试', 'info')
    return false
  }
  const active = [...views.values()].filter(needsGuard)
  const drafts = [...views.keys()].filter(id => composer.hasDraft(id))
  const reasons: string[] = []
  if (active.length) reasons.push(`${active.length} 个任务可能被中断（${active.slice(0, 3).map(v => v.info.name).join('、')}）`)
  if (drafts.length) reasons.push(`${drafts.length} 份草稿将保存在本机`)
  if (reasons.length && !window.confirm(reasons.join('\n') + '\n确定' + action + '？')) return false
  if (!saveWorkspace('previous') && !window.confirm('工作区或草稿保存失败，仍要' + action + '？')) return false
  quitting = true
  return true
}

// ---------- misc ----------

function toggleZoom() {
  if (!focused) return
  zoomed = zoomed ? null : focused
  render()
  focusPane(focused)
}

function toast(msg: string, kind: 'error' | 'info' = 'error') {
  const t = document.createElement('div')
  t.className = kind === 'info' ? 'toast info' : 'toast'
  t.textContent = msg
  document.body.append(t)
  setTimeout(() => t.remove(), 8000)
  t.onclick = () => t.remove()
}

async function copySelection() {
  const sel = focused && views.get(focused)?.term.getSelection()
  if (sel) await navigator.clipboard.writeText(sel)
}

async function paste() {
  await pasteClipboardToPane({
    targetId: focused,
    getPane: (id) => {
      const v = views.get(id)
      return v ? { mode: v.info.mode, terminal: normalizeTerminalMode(v.info.terminal), term: v.term } : undefined
    },
    clipboard: navigator.clipboard,
    saveClipboardImage: (mimeType, dataBase64) => api.saveClipboardImage(mimeType, dataBase64),
    toast: (msg, kind) => toast(msg, kind),
  })
}

// ---------- snippets & composer ----------

/**
 * Pastes text into a pane; with submit, records Enter and sends '\r' SUBMIT_DELAY ms later.
 * Resolves false when the pane is gone; rejects when writePane fails.
 */
async function sendText(id: string, text: string, submit: boolean): Promise<boolean> {
  return sendPaneText(views, (paneId, data) => api.writePane(paneId, data), id, text, submit)
}

async function sendComposerMessage(id: string, text: string, attachments: ComposerAttachment[]): Promise<boolean> {
  const v = views.get(id)
  if (!v) return false
  const restored = attachments.filter(a => !a.previewUrl)
  if (restored.length) {
    const paths = await api.resolvePaths(id, restored.map(a => a.winPath))
    const missing = restored.filter((_, i) => !paths[i])
    if (missing.length) throw new Error('请重新粘贴已过期的图片：' + missing.map(a => a.name).join('、'))
  }
  return sendPaneComposerMessage(
    views,
    (paneId, data) => api.writePane(paneId, data),
    id,
    v.info.mode,
    text,
    attachments,
    normalizeTerminalMode(v.info.terminal),
  )
}

function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err)
}

async function sendFocused(text: string, submit: boolean) {
  if (!focused) {
    toast('没有打开的格子')
    return
  }
  try {
    if (!(await sendText(focused, text, submit))) toast('格子已关闭')
  } catch (err) {
    toast(`发送失败：${errorText(err)}`)
  }
}

function openPalette() {
  if (history.open) history.hide()
  snippetPalette.show()
}

function openComposer() {
  if (!focused || !views.has(focused)) {
    toast('没有打开的格子')
    return
  }
  if (history.open) history.hide()
  composer.show(focused)
}

function openFileOpenSettings() {
  if (history.open) history.hide()
  fileOpenSettings.show()
}

function openUsageModal(id = focused) {
  if (history.open) history.hide()
  usageModal.toggle(id ?? undefined, id ? views.get(id)?.info.terminal : undefined)
}

function openChangeDirPicker(id: string | null, toggle: boolean) {
  if (!id || !views.has(id)) {
    toast('没有打开的格子')
    return
  }
  if (history.open) history.hide()
  const opts = {
    purpose: 'change' as const,
    onPick: (dir: string) => void changePaneDir(id, dir),
  }
  if (toggle) dirPicker.toggle(opts)
  else dirPicker.show('recent', opts)
}

async function changePaneDir(id: string, dir: string) {
  const v = views.get(id)
  if (!v) {
    toast('格子已关闭')
    return
  }
  if (dir !== v.info.dir && !confirmInterrupt(v, '切换工作目录')) return
  try {
    const { cols, rows } = v.size()
    const res = await api.changePaneDir(id, dir, cols, rows)
    if (!res.changed) {
      toast('当前已在该目录', 'info')
      return
    }
    if (focused === id) views.get(id)?.focus()
  } catch (err) {
    toast(`更改工作目录失败：${errorText(err)}`)
  }
}

async function resumePane(id: string | null) {
  if (!id || !views.has(id)) {
    toast('没有打开的格子')
    return
  }
  const v = views.get(id)!
  if (v.info.mode !== 'agy') {
    toast(plainResumeToast(v.info.terminal), 'info')
    return
  }
  v.setResuming(true)
  try {
    const { cols, rows } = v.size()
    const res = await api.resumePane(id, cols, rows, false)
    if (res.alreadyRunning) {
      toast('当前对话仍在运行中', 'info')
      return
    }
    if (focused === id) views.get(id)?.focus()
  } catch (err) {
    toast(`重进对话失败：${errorText(err)}`)
  } finally {
    views.get(id)?.setResuming(false)
  }
}

async function clearPane(id: string | null) {
  if (!id || !views.has(id)) return
  try {
    await clearPaneInput(views, (paneId, data) => api.writePane(paneId, data), id)
  } catch (err) {
    toast(`清空输入失败：${errorText(err)}`)
  }
}

function onAction(a: Action) {
  if (restoring || quitting) return
  menu.classList.add('hidden')
  hideWtMenu()
  hidePermMenu()
  if (dirPicker.open && !isModalAllowedAction(a)) return
  // Palette, composer, and settings only react to their own shortcuts.
  if (snippetPalette.open) {
    if (a === 'palette') snippetPalette.hide()
    return
  }
  if (composer.open) {
    if (a === 'composer') composer.hide()
    else if (a === 'clearInput') composer.clear()
    return
  }
  if (fileOpenSettings.open) {
    if (a === 'openSettings') fileOpenSettings.hide()
    return
  }
  if (usageModal.open) {
    if (a === 'usage') usageModal.hide()
    return
  }
  if (updateModal.open) return
  switch (a) {
    case 'tasks':
      if (history.open) history.hide()
      tasks.setOpen(!tasks.open)
      focusPane(focused)
      return
    case 'nextPending': return tasks.jumpNext()
    case 'balance': return balancePanes()
    case 'undoClose': return undoClose()
    case 'splitRight': return newPane('row', 'agy')
    case 'splitDown': return newPane('col', 'agy')
    case 'newPlain': return newPane('row', 'plain')
    case 'openDir':
      if (history.open) history.hide()
      dirPicker.toggle({ purpose: 'new', defaultTerminal: defaultTerminalMode, defaultPaneMode: 'agy' })
      return
    case 'changeDir':
      openChangeDirPicker(focused, true)
      return
    case 'clearInput':
      void clearPane(focused)
      return
    case 'resumePane':
      void resumePane(focused)
      return
    case 'close': return closePane(focused)
    case 'zoom': return toggleZoom()
    case 'history':
      if (dirPicker.open) dirPicker.hide()
      history.toggle()
      return
    case 'copy': return copySelection()
    case 'paste': return paste()
    case 'palette': return openPalette()
    case 'composer': return openComposer()
    case 'openSettings': return openFileOpenSettings()
    case 'usage': return openUsageModal()
    case 'cyclePermission':
      choosePermission()
      return
    case 'fontUp':
    case 'fontDown':
    case 'fontReset': {
      const v = focused && views.get(focused)
      if (v) v.setFontSize(a === 'fontReset' ? FONT_DEFAULT : v.fontSize + (a === 'fontUp' ? 1 : -1))
      return
    }
  }
  if (!root || !focused || zoomed) return
  const dir = ({ focusLeft: 'left', focusRight: 'right', focusUp: 'up', focusDown: 'down' } as const)[a]
  const n = neighbor(root, focused, dir)
  if (n) focusPane(n)
}

window.addEventListener(
  'keydown',
  (e) => {
    const modal = dirPicker.open
      ? dirPicker.el
      : snippetPalette.open
        ? snippetPalette.el
        : composer.open
          ? composer.el
          : fileOpenSettings.open
            ? fileOpenSettings.el
            : usageModal.open
              ? usageModal.el
              : updateModal.open
                ? updateModal.el
                : null
    if (modal) {
      if (e.key === 'Escape') {
        if (e.isComposing) return // let Esc cancel IME composition first
        e.preventDefault()
        e.stopPropagation()
        if (dirPicker.open) dirPicker.hide()
        else if (snippetPalette.open) snippetPalette.escape()
        else if (composer.open) composer.hide()
        else if (fileOpenSettings.open) fileOpenSettings.hide()
        else if (usageModal.open) usageModal.hide()
        else updateModal.hide()
        return
      }
      const inPicker = e.target instanceof globalThis.Node && modal.contains(e.target)
      if (
        !inPicker &&
        (e.key === 'Enter' ||
          e.key === 'Tab' ||
          e.key === 'ArrowUp' ||
          e.key === 'ArrowDown' ||
          e.key === 'ArrowLeft' ||
          e.key === 'ArrowRight')
      ) {
        e.preventDefault()
        e.stopPropagation()
      }
      return
    }
    if (!menu.classList.contains('hidden')) {
      if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        menu.classList.add('hidden')
        focusPane(focused)
      } else if (!menu.contains(e.target as globalThis.Node)) menu.classList.add('hidden')
      return
    }
    if (!wtMenu.classList.contains('hidden')) {
      const r = handleWorktreeMenuKey(e.key)
      if (r.block) {
        e.preventDefault()
        e.stopPropagation()
      }
      if (r.close) {
        hideWtMenu()
        if (focused) views.get(focused)?.focus()
      }
      return
    }
    if (!permMenu.classList.contains('hidden')) {
      const options = Array.from(permMenu.querySelectorAll<HTMLElement>('.perm-item'))
      const index = options.findIndex(el => el.classList.contains('selected'))
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        const next = (index + (e.key === 'ArrowDown' ? 1 : -1) + options.length) % options.length
        options[index]?.classList.remove('selected')
        options[next].classList.add('selected')
      } else if (e.key === 'Enter') options[index]?.click()
      const r = handlePermissionMenuKey(e.key)
      if (r.block) {
        e.preventDefault()
        e.stopPropagation()
      }
      if (r.close) {
        hidePermMenu()
        if (focused) views.get(focused)?.focus()
      }
      return
    }
    if (e.key === 'Escape' && history.open) history.hide()
  },
  true,
)

// ---------- boot ----------

onEvent<{ id: string; data: string }>('pane:data', ({ id, data }) => {
  const v = views.get(id)
  if (v) v.write(data)
  else pending.set(id, [...(pending.get(id) ?? []), data])
})
onEvent<{ id: string }>('pane:exit', ({ id }) => onExit(id))
onEvent<{ id: string; running: boolean }>('pane:command-running', ({ id, running }) => {
  const view = views.get(id)
  if (view) view.commandRunning = running
})
onEvent<{ id: string; convId: string }>('pane:conv', ({ id, convId }) => {
  const v = views.get(id)
  if (!v) {
    if (starting || restoring) pendingConv.set(id, convId)
    return
  }
  v.update({ convId })
  composer.bindDraft(id, sessionKey(v.info))
  if (history.open) void history.refresh()
})
onEvent<PaneRestartedPayload>('pane:restarted', ({ pane, reason }) => {
  const v = views.get(pane.id)
  if (!v) return
  v.onRestarted(pane, reason)
  if (pane.convId) composer.bindDraft(pane.id, sessionKey(pane))
  refreshTitle()
})
onEvent<PaneAgyStatePayload>('pane:agy-state', ({ id, state }) => {
  const v = views.get(id)
  if (!v || quitting || closing.has(id)) return
  const newlyExited = state === 'exited' && !v.agyExited
  v.setAgyState(state)
  if (newlyExited) {
    v.flash()
    if (!document.hasFocus()) api.flashTaskbar().catch(() => {})
  }
  syncTasks()
  refreshTitle()
})
onEvent<PanePermissionPolicyPayload>('pane:permission-policy', ({ id, policy }) => views.get(id)?.setPermissionPolicy(policy))
onEvent<PaneRenamedPayload>('pane:renamed', ({ id, name }) => {
  views.get(id)?.applyRenamed(name)
  if (history.open) void history.refresh()
})
onEvent<PaneGitPayload>('pane:git', (payload) => views.get(payload.id)?.setBranch(payload))
onEvent<{ id: string; message: string }>('pane:alert', ({ id, message }) => {
  const v = id ? views.get(id) : undefined
  if (v) v.alert(message)
  toast(message)
})
onEvent<UpdateStatus>('update:available', (st) => {
  latestUpdate = st
  setUpdateFlow(st.staged ? { kind: 'ready', status: st } : { kind: 'available', status: st })
})
onEvent<UpdateProgress>('update:progress', (p) => {
  if (updateFlow.kind !== 'downloading' && updateFlow.kind !== 'available') return
  setUpdateFlow({
    kind: 'downloading',
    status: updateFlow.status,
    downloaded: p.downloaded,
    total: p.total,
  })
})

function setUpdateFlow(next: UpdateFlowState) {
  updateFlow = next
  updateBanner.sync(next, updateModal.open)
  if (updateModal.open) updateModal.syncFlow(next)
}

function openUpdateModal() {
  if (history.open) history.hide()
  updateModal.show(updateFlow)
}

async function checkForUpdate(manual: boolean) {
  if (manual) setUpdateFlow({ kind: 'checking' })
  try {
    const st = await api.checkUpdate(manual)
    latestUpdate = st
    if (st.available) {
      setUpdateFlow(st.staged ? { kind: 'ready', status: st } : { kind: 'available', status: st })
    } else {
      setUpdateFlow({ kind: 'uptodate', status: st })
      if (manual && !updateModal.open) {
        toast(`当前已是最新版本（${formatVersionLabel(st.currentVersion)}）`, 'info')
      }
    }
  } catch (err) {
    if (manual) {
      setUpdateFlow({
        kind: 'error',
        message: `检查更新失败：${errorText(err)}`,
        releaseUrl: latestUpdate?.releaseUrl ?? 'https://github.com/Sun23568/super-agy-terminal/releases',
      })
    }
  }
}

async function downloadPendingUpdate() {
  if (!latestUpdate?.available) return
  setUpdateFlow({ kind: 'downloading', status: latestUpdate, downloaded: 0, total: 0 })
  try {
    const st = await api.downloadUpdate()
    latestUpdate = st
    setUpdateFlow({ kind: 'ready', status: st })
  } catch (err) {
    const msg = errorText(err)
    const readOnly = msg.includes('无写入权限')
    setUpdateFlow({
      kind: 'error',
      message: `下载更新失败：${msg}`,
      releaseUrl: latestUpdate.releaseUrl,
      readOnlyDir: readOnly,
      canRetryDownload: !readOnly,
    })
  }
}

async function applyPendingUpdate() {
  if (quitting || !prepareQuit('安装更新并重启')) return
  try {
    await api.applyUpdate()
  } catch (err) {
    quitting = false
    setUpdateFlow({
      kind: 'error',
      message: `启动更新失败：${errorText(err)}`,
      releaseUrl: latestUpdate?.releaseUrl ?? 'https://github.com/Sun23568/super-agy-terminal/releases',
      canRetryDownload: true,
    })
  }
}

async function skipUpdate(ver: string) {
  try {
    await api.skipUpdateVersion(ver)
    if (latestUpdate) {
      latestUpdate = { ...latestUpdate, skipped: ver !== '' }
      setUpdateFlow({ kind: 'available', status: latestUpdate })
    }
    if (ver) {
      updateBanner.hide()
      toast(`已跳过版本 ${formatVersionLabel(ver)}`, 'info')
    } else {
      toast('已恢复该版本提醒', 'info')
    }
  } catch (err) {
    toast(`更新跳过设置失败：${errorText(err)}`)
  }
}

async function saveUpdateProxy(proxy: string) {
  await api.setUpdateProxy(proxy)
}

async function openReleasesPage(url: string) {
  try {
    await api.openExternalUrl(url)
  } catch (err) {
    toast(`无法打开下载页：${errorText(err)}`)
  }
}

bindKeys(onAction)
onEvent('app:closing', () => {
  const approve = !quitting && prepareQuit('退出 superTer')
  api.resolveClose(approve).catch(err => {
    quitting = false
    toast('退出失败：' + errorText(err))
  })
})
api.enableCloseGuard().catch(err => toast('启用退出保护失败：' + errorText(err)))
syncTasks()
api.palette().then((p) => (palette = p))
api.appVersion().then((v) => (appVer = v)).catch(() => {})
render()
void (async () => {
  try {
    const cfg = await api.getTerminalConfig()
    defaultTerminalMode = normalizeTerminalMode(cfg.defaultMode)
    terminalBackends = cfg.backends ?? []
    if (!root) render()
  } catch {
    // Keep default fallback when terminal config lookup fails.
  }
  const previous = loadWorkspace('previous')
  if (!root && previous && readLocal('autoRestore') === true) {
    await restoreWorkspace(previous)
  } else if (!root) {
    await newPane('row', 'agy', '', defaultTerminalMode)
  }
})()
