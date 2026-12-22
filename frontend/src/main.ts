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
  type UpdateProgress,
  type UpdateStatus,
} from './api'
import { clearPaneInput } from './clear-input'
import { handleWorktreeMenuKey, shouldRefreshGitOnStatusTransition, worktreeLabel } from './git-branch'
import {
  PERMISSION_POLICIES,
  handlePermissionMenuKey,
  nextPermissionPolicy,
  normalizePermissionPolicy,
  permissionPolicyMeta,
} from './permission-policy'
import { bindKeys, isModalAllowedAction, type Action } from './keys'
import { leaves, movePane, neighbor, removePane, setRatio, splitPane, type Node, type Path, type Side } from './layout'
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
import { STATUS_ENABLED, clearUnread, onTick, titleSummary } from './status'

const main = document.getElementById('main')!
const views = new Map<string, PaneView>()
const pending = new Map<string, string[]>() // data that arrived before the view existed
const exitedEarly = new Set<string>() // pane:exit that arrived before the view existed
let root: Node | null = null
let focused: string | null = null
let zoomed: string | null = null
let palette: string[] = []
let appVer = 'dev'
let latestUpdate: UpdateStatus | null = null
let updateFlow: UpdateFlowState = { kind: 'idle' }
let dragging: string | null = null

const history = new HistoryPanel(
  pick,
  () => focusPane(focused),
  (msg) => toast(msg),
)
document.body.append(history.el)
const dirPicker = new DirPicker(
  (dir) => newPane('row', 'agy', dir),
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

function render() {
  main.replaceChildren()
  if (!root) {
    const hint = document.createElement('div')
    hint.className = 'empty-hint'
    hint.innerHTML = '按 <b>Ctrl+Shift+D</b> 新建格子，<b>Ctrl+Shift+H</b> 打开历史'
    main.append(hint)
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
    if (moved && root) root = setRatio(root, path, ratio)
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
    })
    if (state !== v.status) {
      v.setStatus(state)
      if (shouldRefreshGitOnStatusTransition(prevStatus, state.status)) {
        api.refreshGit(v.id).catch(() => {})
      }
    }
    if (notify) {
      notified = true
      v.flash()
    }
  }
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

function addView(info: PaneInfo, dir: 'row' | 'col') {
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
    onResumeClick: (id) => void resumePane(id, false),
    onUsageClick: () => openUsageModal(),
    onToast: (msg) => toast(msg),
  })
  setupDrag(v)
  views.set(info.id, v)
  for (const chunk of pending.get(info.id) ?? []) v.write(chunk)
  pending.delete(info.id)
  zoomed = null
  root = splitPane(root, focused, info.id, dir)
  render()
  focusPane(info.id)
}

function currentDir(): string {
  return (focused && views.get(focused)?.info.dir) || ''
}

function currentSize() {
  return (focused && views.get(focused)?.size()) || { cols: 80, rows: 24 }
}

async function newPane(dir: 'row' | 'col', mode: Mode, cwd = currentDir()) {
  try {
    const { cols, rows } = currentSize()
    const info = await api.createPane(cwd, mode, cols, rows)
    addView(info, dir)
  } catch (err) {
    toast(`新建格子失败：${err}`)
  }
}

async function pick(rec: HistoryRecord) {
  try {
    const { cols, rows } = currentSize()
    const res = await api.restoreFromHistory(rec.key, cols, rows)
    if (res.focusExisting) {
      if (!views.has(res.pane.id)) return // a concurrent restore is mounting it
      if (zoomed && zoomed !== res.pane.id) {
        zoomed = null
        render()
      }
      focusPane(res.pane.id)
      views.get(res.pane.id)!.flash()
      return
    }
    addView(res.pane, 'row')
  } catch (err) {
    toast(`恢复失败：${err}`)
  }
}

function closePane(id: string | null) {
  if (!id) return
  views.get(id)?.titlebar.classList.add('closing')
  api.closePane(id).catch(() => onExit(id)) // backend no longer knows it: drop it from the UI
}

function onExit(id: string) {
  const v = views.get(id)
  if (!v) {
    exitedEarly.add(id)
    return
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
    render()
    focusPane(src)
  })
}

function clearDrop() {
  for (const v of views.values()) delete v.el.dataset.drop
}

// ---------- file drop ----------

function anyModalOpen(): boolean {
  return dirPicker.open || snippetPalette.open || composer.open || fileOpenSettings.open || usageModal.open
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
  v.term.paste(formatDropped(paths, v.info.mode))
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

  wtMenu.replaceChildren()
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
      api.selectGitWorktree(id, item.gitDir).catch((err) => toast(`切换 worktree 失败：${errorText(err)}`))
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
  if (!v || v.info.mode !== 'agy') {
    hidePermMenu()
    return
  }
  const current = normalizePermissionPolicy(v.info.permissionPolicy)
  permMenu.replaceChildren()
  for (const item of PERMISSION_POLICIES) {
    const active = item.value === current
    const el = document.createElement('div')
    el.className = active ? 'menu-item perm-item active' : 'menu-item perm-item'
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
  if (!v) return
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

async function cycleFocusedPermission() {
  if (!focused || !views.has(focused)) {
    toast('没有打开的格子')
    return
  }
  const v = views.get(focused)!
  if (v.info.mode !== 'agy') {
    toast('当前为普通 cmd 格子，无需设置权限标准', 'info')
    return
  }
  await setPanePermission(focused, nextPermissionPolicy(v.info.permissionPolicy))
}

function showMenu(id: string, x: number, y: number) {
  hideWtMenu()
  hidePermMenu()
  focusPane(id)
  const v = views.get(id)!
  menu.replaceChildren()
  const item = (label: string, key: string, fn: () => void) => {
    const el = document.createElement('div')
    el.className = 'menu-item'
    el.innerHTML = `<span>${label}</span><kbd>${key}</kbd>`
    el.onclick = () => {
      menu.classList.add('hidden')
      fn()
    }
    menu.append(el)
  }
  item('向右切分 (agy)', 'Ctrl+Shift+D', () => newPane('row', 'agy'))
  item('向下切分 (agy)', 'Ctrl+Shift+E', () => newPane('col', 'agy'))
  item('新建干净 cmd', 'Ctrl+Shift+N', () => newPane('row', 'plain'))
  item('选择目录新建', 'Ctrl+Shift+O', () => {
    if (history.open) history.hide()
    dirPicker.show('recent', { purpose: 'new' })
  })
  item('更改工作目录', 'Ctrl+Shift+G', () => openChangeDirPicker(id, false))
  item('改名', '双击名字', () => v.startRename())
  item('清空输入框', 'Ctrl+Shift+Backspace', () => void clearPane(id))
  if (v.info.mode === 'agy') {
    item('重新进入对话', 'Ctrl+Shift+R', () => void resumePane(id, !v.agyExited))
    const permRow = document.createElement('div')
    permRow.className = 'menu-perm-section'
    const permHead = document.createElement('div')
    permHead.className = 'menu-perm-head'
    permHead.innerHTML = '<span>权限标准</span><kbd>Ctrl+Shift+M</kbd>'
    const permPills = document.createElement('div')
    permPills.className = 'menu-perm-pills'
    const curPolicy = normalizePermissionPolicy(v.info.permissionPolicy)
    for (const opt of PERMISSION_POLICIES) {
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.className = opt.value === curPolicy ? `menu-perm-pill ${opt.badgeClass} active` : `menu-perm-pill ${opt.badgeClass}`
      btn.textContent = opt.shortLabel
      btn.title = `${opt.label}：${opt.description}`
      btn.onclick = () => {
        menu.classList.add('hidden')
        void setPanePermission(id, opt.value)
      }
      permPills.append(btn)
    }
    permRow.append(permHead, permPills)
    menu.append(permRow)
  }
  item('指令面板', 'Ctrl+Shift+P', () => openPalette())
  item('多行输入', 'Ctrl+Shift+I', () => openComposer())
  item(zoomed === id ? '还原' : '放大', 'Ctrl+Shift+Enter', () => toggleZoom())
  item('恢复默认字号', 'Ctrl+Shift+0', () => v.setFontSize(FONT_DEFAULT))
  item('打开方式设置', 'Ctrl+Shift+,', () => openFileOpenSettings())
  item('查看用量 (/usage)', 'Ctrl+Shift+U', () => openUsageModal())
  item(`版本与更新（${formatVersionLabel(appVer)}）`, '', () => openUpdateModal())
  const sw = document.createElement('div')
  sw.className = 'swatches'
  for (const c of palette) {
    const s = document.createElement('span')
    s.style.background = c
    s.onclick = () => {
      menu.classList.add('hidden')
      api.setPaneColor(id, c)
      v.update({ color: c })
    }
    sw.append(s)
  }
  menu.append(sw)
  item('关闭', 'Ctrl+Shift+W', () => closePane(id))
  menu.classList.remove('hidden')
  const w = Math.max(240, menu.offsetWidth + 8)
  const h = Math.max(400, menu.offsetHeight + 8)
  menu.style.left = `${Math.max(0, Math.min(x, window.innerWidth - w))}px`
  menu.style.top = `${Math.max(0, Math.min(y, window.innerHeight - h))}px`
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
      return v ? { mode: v.info.mode, term: v.term } : undefined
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
  return sendPaneComposerMessage(views, (paneId, data) => api.writePane(paneId, data), id, v.info.mode, text, attachments)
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

function openUsageModal() {
  if (history.open) history.hide()
  usageModal.toggle()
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

async function resumePane(id: string | null, force: boolean) {
  if (!id || !views.has(id)) {
    toast('没有打开的格子')
    return
  }
  const v = views.get(id)!
  if (v.info.mode !== 'agy') {
    toast('当前为普通 cmd 格子，无需重进对话', 'info')
    return
  }
  v.setResuming(true)
  try {
    const { cols, rows } = v.size()
    const res = await api.resumePane(id, cols, rows, force)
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
    case 'splitRight': return newPane('row', 'agy')
    case 'splitDown': return newPane('col', 'agy')
    case 'newPlain': return newPane('row', 'plain')
    case 'openDir':
      if (history.open) history.hide()
      dirPicker.toggle({ purpose: 'new' })
      return
    case 'changeDir':
      openChangeDirPicker(focused, true)
      return
    case 'clearInput':
      void clearPane(focused)
      return
    case 'resumePane':
      void resumePane(focused, false)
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
      void cycleFocusedPermission()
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
onEvent<{ id: string; convId: string }>('pane:conv', ({ id, convId }) => views.get(id)?.update({ convId }))
onEvent<PaneRestartedPayload>('pane:restarted', ({ pane, reason }) => {
  const v = views.get(pane.id)
  if (!v) return
  v.onRestarted(pane, reason)
  refreshTitle()
})
onEvent<PaneAgyStatePayload>('pane:agy-state', ({ id, state }) => views.get(id)?.setAgyState(state))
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
  try {
    await api.applyUpdate()
  } catch (err) {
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
api.palette().then((p) => (palette = p))
api.appVersion().then((v) => (appVer = v)).catch(() => {})
render()
newPane('row', 'agy', '')
