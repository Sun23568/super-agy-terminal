import { Terminal, type IDisposable } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { api, b64ToBytes, type PaneGitPayload, type PaneInfo, type PermissionPolicy } from './api'
import { formatBranchDisplay, suppressTitlebarDrag } from './git-branch'
import { formatPermissionButton } from './permission-policy'
import { actionFor } from './keys'
import { FONT_DEFAULT, accumulateWheel, clampFont, wheelDeltaPx } from './font'
import { STATUS_ENABLED, initialStatus, onKey, onOutput, type StatusState } from './status'
import { createPaneLinks, isOscLinkSupported } from './pane-links'
import { applyRemoteRename, finishInlineRename } from './pane-rename'
import {
  applyAgyState,
  dismissExitBanner,
  exitBannerView,
  initialExitBannerState,
  resetExitBanner,
  type ExitBannerState,
} from './exit-banner'

export type PaneHooks = {
  onFocus: (id: string) => void
  onContextMenu: (id: string, x: number, y: number) => void
  onBranchClick?: (id: string, anchor: HTMLElement) => void
  onDirClick?: (id: string) => void
  onPermissionClick?: (id: string, anchor: HTMLElement) => void
  onResumeClick?: (id: string) => void
  onUsageClick?: () => void
  onToast?: (msg: string) => void
}

export class PaneView {
  readonly id: string
  info: PaneInfo
  readonly el: HTMLElement
  readonly term: Terminal
  private fitAddon = new FitAddon()
  private bar: HTMLElement
  private nameEl: HTMLElement
  private branchEl: HTMLElement
  private dirEl: HTMLElement
  private permBtn: HTMLButtonElement
  private usageBtn: HTMLButtonElement
  private alertEl: HTMLElement
  private dotEl: HTMLElement
  private exitBannerEl: HTMLElement
  private exitBannerTextEl: HTMLElement
  private exitBannerBtn: HTMLButtonElement
  private exitBannerCloseBtn: HTMLButtonElement
  private exitBannerState: ExitBannerState = initialExitBannerState()
  private resuming = false
  private body: HTMLElement
  private fontBadgeEl: HTMLElement
  private linkHintEl: HTMLElement
  private opened = false
  private resizeTimer = 0
  private fontBadgeTimer = 0
  private wheelAcc = 0
  private lastSize = ''
  private observer!: ResizeObserver
  private links: ReturnType<typeof createPaneLinks>
  private linkProvider: IDisposable
  private renaming = false
  private disposed = false
  status: StatusState = initialStatus(Date.now())

  constructor(info: PaneInfo, private hooks: PaneHooks) {
    this.id = info.id
    this.info = info
    this.el = document.createElement('div')
    this.el.className = 'pane'
    this.el.dataset.paneId = info.id

    this.bar = document.createElement('div')
    this.bar.className = 'titlebar'
    this.bar.draggable = true
    this.dotEl = document.createElement('span')
    this.dotEl.className = 'status-dot'
    this.nameEl = document.createElement('span')
    this.nameEl.className = 'name'
    this.alertEl = document.createElement('span')
    this.alertEl.className = 'alert hidden'
    this.branchEl = document.createElement('span')
    this.branchEl.className = 'branch hidden'
    this.dirEl = document.createElement('span')
    this.dirEl.className = 'dir clickable'
    this.permBtn = document.createElement('button')
    this.permBtn.type = 'button'
    this.permBtn.className = 'perm-btn hidden'
    this.usageBtn = document.createElement('button')
    this.usageBtn.type = 'button'
    this.usageBtn.className = 'usage-btn'
    this.usageBtn.textContent = '用量'
    this.usageBtn.title = '查看账号用量 /usage (Ctrl+Shift+U)'
    if (STATUS_ENABLED) this.bar.append(this.dotEl)
    this.bar.append(this.nameEl, this.alertEl, this.branchEl, this.dirEl, this.permBtn, this.usageBtn)

    this.exitBannerEl = document.createElement('div')
    this.exitBannerEl.className = 'exit-banner hidden'
    this.exitBannerTextEl = document.createElement('span')
    this.exitBannerTextEl.className = 'exit-banner-text'
    this.exitBannerBtn = document.createElement('button')
    this.exitBannerBtn.type = 'button'
    this.exitBannerBtn.className = 'exit-banner-btn'
    this.exitBannerBtn.onclick = (e) => {
      e.stopPropagation()
      if (this.resuming) return
      this.hooks.onResumeClick?.(this.id)
    }
    this.exitBannerCloseBtn = document.createElement('button')
    this.exitBannerCloseBtn.type = 'button'
    this.exitBannerCloseBtn.className = 'exit-banner-close'
    this.exitBannerCloseBtn.textContent = '×'
    this.exitBannerCloseBtn.title = '隐藏提示'
    this.exitBannerCloseBtn.onclick = (e) => {
      e.stopPropagation()
      this.exitBannerState = dismissExitBanner(this.exitBannerState)
      this.renderExitBanner()
      this.focus()
    }
    this.exitBannerEl.append(this.exitBannerTextEl, this.exitBannerBtn, this.exitBannerCloseBtn)

    this.body = document.createElement('div')
    this.body.className = 'term'
    this.fontBadgeEl = document.createElement('div')
    this.fontBadgeEl.className = 'font-badge hidden'
    this.linkHintEl = document.createElement('div')
    this.linkHintEl.className = 'link-hint hidden'
    this.linkHintEl.textContent = 'Ctrl + 点击打开'
    this.el.append(this.bar, this.exitBannerEl, this.body, this.fontBadgeEl, this.linkHintEl)

    this.term = new Terminal({
      fontFamily: 'Cascadia Mono, Consolas, "Microsoft YaHei Mono", monospace',
      fontSize: FONT_DEFAULT,
      scrollback: 10000,
      cursorBlink: true,
      allowProposedApi: true,
      theme: { background: '#0c0c0c' },
      windowsPty: { backend: 'conpty' },
      linkHandler: {
        allowNonHttpProtocols: true,
        activate: (e, uri) => {
          void this.links.activateOscLink(uri, e)
        },
        hover: (e, uri) => {
          if (isOscLinkSupported(uri)) this.showLinkHint(e)
        },
        leave: () => {
          this.hideLinkHint()
        },
      },
    })
    this.links = createPaneLinks({
      paneId: this.id,
      getBuffer: () => this.term.buffer.active,
      getCols: () => this.term.cols,
      isDisposed: () => this.disposed,
      resolvePaths: (paneId, candidates) => api.resolvePaths(paneId, candidates),
      openInEditor: (path, line, col) => api.openInEditor(path, line, col),
      openExternalUrl: (url) => api.openExternalUrl(url),
      onHoverLink: (event) => this.showLinkHint(event),
      onLeaveLink: () => this.hideLinkHint(),
      onToast: (msg) => this.hooks.onToast?.(msg),
    })
    this.linkProvider = this.term.registerLinkProvider({
      provideLinks: (y, cb) => this.links.provideLinks(y, cb),
    })
    this.term.loadAddon(this.fitAddon)
    this.term.attachCustomKeyEventHandler((e) => actionFor(e) === null)
    this.term.onData((d) => {
      this.recordKey(d.includes('\r'))
      api.writePane(this.id, d)
    })

    this.bar.addEventListener('mousedown', () => this.hooks.onFocus(this.id))
    this.body.addEventListener('mousedown', () => this.hooks.onFocus(this.id))
    this.body.addEventListener(
      'wheel',
      (e) => {
        if (!e.ctrlKey) return
        e.preventDefault()
        e.stopPropagation()
        const r = accumulateWheel(this.wheelAcc, wheelDeltaPx(e.deltaY, e.deltaMode))
        this.wheelAcc = r.acc
        if (r.steps !== 0) this.setFontSize(this.fontSize + r.steps)
      },
      { capture: true, passive: false },
    )
    this.nameEl.addEventListener('dblclick', (e) => {
      e.stopPropagation()
      this.startRename()
    })
    this.bar.addEventListener('contextmenu', (e) => {
      e.preventDefault()
      this.hooks.onContextMenu(this.id, e.clientX, e.clientY)
    })
    this.branchEl.addEventListener('mousedown', (e) => {
      if (!this.branchEl.classList.contains('clickable')) return
      e.stopPropagation()
      suppressTitlebarDrag(this.bar, window)
      this.hooks.onFocus(this.id)
    })
    this.branchEl.addEventListener('dragstart', (e) => {
      if (!this.branchEl.classList.contains('clickable')) return
      e.preventDefault()
      e.stopPropagation()
    })
    this.branchEl.addEventListener('click', (e) => {
      if (!this.branchEl.classList.contains('clickable')) return
      e.stopPropagation()
      this.hooks.onBranchClick?.(this.id, this.branchEl)
    })
    this.dirEl.addEventListener('mousedown', (e) => {
      e.stopPropagation()
      suppressTitlebarDrag(this.bar, window)
      this.hooks.onFocus(this.id)
    })
    this.dirEl.addEventListener('dragstart', (e) => {
      e.preventDefault()
      e.stopPropagation()
    })
    this.dirEl.addEventListener('click', (e) => {
      e.stopPropagation()
      this.hooks.onDirClick?.(this.id)
    })
    this.permBtn.addEventListener('mousedown', (e) => {
      e.stopPropagation()
      suppressTitlebarDrag(this.bar, window)
      this.hooks.onFocus(this.id)
    })
    this.permBtn.addEventListener('dragstart', (e) => {
      e.preventDefault()
      e.stopPropagation()
    })
    this.permBtn.addEventListener('click', (e) => {
      e.stopPropagation()
      this.hooks.onPermissionClick?.(this.id, this.permBtn)
    })
    this.usageBtn.addEventListener('mousedown', (e) => {
      e.stopPropagation()
      suppressTitlebarDrag(this.bar, window)
      this.hooks.onFocus(this.id)
    })
    this.usageBtn.addEventListener('dragstart', (e) => {
      e.preventDefault()
      e.stopPropagation()
    })
    this.usageBtn.addEventListener('click', (e) => {
      e.stopPropagation()
      this.hooks.onUsageClick?.()
    })
    this.body.addEventListener('mouseleave', () => this.hideLinkHint())
    this.exitBannerEl.addEventListener('mousedown', () => this.hooks.onFocus(this.id))
    this.alertEl.addEventListener('click', (e) => {
      e.stopPropagation()
      window.alert(this.alertEl.title)
      this.alertEl.classList.add('hidden')
    })
    this.observer = new ResizeObserver(() => this.scheduleFit())
    this.observer.observe(this.body)
    this.render()
    this.setStatus(this.status)
  }

  /** Must be called once the element is in the document (again after every re-render). */
  attach() {
    if (!this.opened) {
      this.term.open(this.body)
      this.opened = true
      this.term.textarea?.addEventListener('focus', () => this.hooks.onFocus(this.id))
    } else {
      // Re-inserting the DOM resets the viewport scroll; restore the buffer position.
      const y = this.term.buffer.active.viewportY
      requestAnimationFrame(() => this.term.scrollToLine(y))
    }
    this.scheduleFit()
    this.term.refresh(0, this.term.rows - 1)
  }

  write(b64: string) {
    if (STATUS_ENABLED) this.setStatus(onOutput(this.status, Date.now()))
    this.term.write(b64ToBytes(b64))
  }

  /** Record user key input for echo suppression and Enter arming. */
  recordKey(isEnter: boolean) {
    if (STATUS_ENABLED) this.setStatus(onKey(this.status, Date.now(), isEnter))
  }

  /** Store the status state and reflect it on the status dot. */
  setStatus(s: StatusState) {
    this.status = s
    this.dotEl.classList.toggle('running', s.status === 'running')
    this.dotEl.classList.toggle('done', s.status === 'done')
    this.dotEl.classList.toggle('waiting', s.status === 'waiting')
    this.dotEl.classList.toggle('unread', s.unread)
    this.dotEl.title = { running: '进行中', done: '完成', waiting: '等待输入' }[s.status]
  }

  /** Text currently visible in the terminal viewport. */
  screenText(): string {
    const buf = this.term.buffer.active
    const lines: string[] = []
    for (let y = buf.viewportY; y < buf.viewportY + this.term.rows; y++) {
      lines.push(buf.getLine(y)?.translateToString(true) ?? '')
    }
    return lines.join('\n')
  }

  focus() {
    this.term.focus()
  }

  setFocused(f: boolean) {
    this.el.classList.toggle('focused', f)
  }

  setZoomed(z: boolean) {
    this.el.classList.toggle('zoomed', z)
  }

  update(patch: Partial<PaneInfo>) {
    this.info = { ...this.info, ...patch }
    this.render()
    this.renderExitBanner()
  }

  applyRenamed(name: string) {
    const res = applyRemoteRename({ currentName: this.info.name, editing: this.renaming }, name)
    this.info = { ...this.info, name: res.state.currentName }
    if (res.shouldRender) this.render()
  }

  get mode() {
    return this.info.mode
  }

  get agyExited(): boolean {
    return this.exitBannerState.agyExited
  }

  setAgyState(state: 'running' | 'exited') {
    if (this.info.mode !== 'agy') return
    this.exitBannerState = applyAgyState(this.exitBannerState, state)
    if (state === 'running') this.resuming = false
    this.renderExitBanner()
  }

  setResuming(busy: boolean) {
    this.resuming = busy
    this.renderExitBanner()
  }

  onRestarted(info: PaneInfo, reason: 'dir' | 'resume' | 'permission') {
    this.info = info
    this.exitBannerState = resetExitBanner()
    this.resuming = false
    this.hideLinkHint()
    this.links.clear()
    this.term.reset()
    if (STATUS_ENABLED) this.setStatus(initialStatus(Date.now()))
    if (reason === 'dir') this.setBranch('')
    this.render()
    this.renderExitBanner()
  }

  setBranch(payload: string | PaneGitPayload) {
    const normalized: PaneGitPayload = typeof payload === 'string' ? { id: this.id, branch: payload } : payload
    const d = formatBranchDisplay(normalized)
    this.branchEl.textContent = d.text
    this.branchEl.title = d.title
    this.branchEl.classList.toggle('hidden', !d.visible)
    this.branchEl.classList.toggle('clickable', d.clickable)
    this.branchEl.classList.toggle('worktree', d.isWorktree)
    this.branchEl.classList.toggle('manual', d.manual)
  }

  setPermissionPolicy(policy: PermissionPolicy) {
    this.info = { ...this.info, permissionPolicy: policy }
    this.renderPermission()
  }

  alert(msg: string) {
    this.alertEl.title = msg
    this.alertEl.textContent = '⚠ PowerShell'
    this.alertEl.classList.remove('hidden')
  }

  flash() {
    this.bar.classList.remove('flash')
    void this.bar.offsetWidth
    this.bar.classList.add('flash')
  }

  get titlebar() {
    return this.bar
  }

  get fontSize(): number {
    return this.term.options.fontSize ?? FONT_DEFAULT
  }

  /** Applies clamped font size, re-fits the terminal, and shows the size badge briefly. */
  setFontSize(n: number) {
    const size = clampFont(n)
    this.term.options.fontSize = size
    this.scheduleFit()
    this.showFontBadge(size)
  }

  size() {
    return { cols: this.term.cols || 80, rows: this.term.rows || 24 }
  }

  dispose() {
    this.disposed = true
    clearTimeout(this.resizeTimer)
    clearTimeout(this.fontBadgeTimer)
    this.hideLinkHint()
    this.links.clear()
    this.linkProvider.dispose()
    this.observer.disconnect()
    this.term.dispose()
    this.el.remove()
  }

  startRename() {
    if (this.renaming) return
    this.renaming = true
    const input = document.createElement('input')
    input.className = 'rename'
    input.value = this.info.name
    this.bar.draggable = false
    this.nameEl.replaceWith(input)
    input.focus()
    input.select()
    let done = false
    const finish = (save: boolean, refocus: boolean) => {
      if (done) return
      done = true
      const res = finishInlineRename({ currentName: this.info.name, editing: this.renaming }, input.value, save)
      this.renaming = res.state.editing
      input.replaceWith(this.nameEl)
      this.bar.draggable = true
      this.info = { ...this.info, name: res.state.currentName }
      if (res.commitName) {
        api.renamePane(this.id, res.commitName)
      }
      if (res.shouldRender) this.render()
      if (refocus) this.focus()
    }
    input.addEventListener('keydown', (e) => {
      e.stopPropagation()
      if (e.key === 'Enter') finish(true, true)
      if (e.key === 'Escape') finish(false, true)
    })
    // Blur means the user clicked elsewhere; keep focus where they clicked.
    input.addEventListener('blur', () => finish(true, false))
  }

  private showLinkHint(event: MouseEvent) {
    if (this.disposed) return
    const rect = this.el.getBoundingClientRect()
    this.linkHintEl.classList.remove('hidden')
    const w = this.linkHintEl.offsetWidth || 100
    const h = this.linkHintEl.offsetHeight || 22
    const left = Math.max(6, Math.min(event.clientX - rect.left + 8, rect.width - w - 6))
    let top = event.clientY - rect.top - h - 8
    if (top < 26) top = Math.min(rect.height - h - 6, event.clientY - rect.top + 14)
    this.linkHintEl.style.left = `${left}px`
    this.linkHintEl.style.top = `${top}px`
  }

  private hideLinkHint() {
    this.linkHintEl.classList.add('hidden')
  }

  private showFontBadge(size: number) {
    this.fontBadgeEl.textContent = `${size}px`
    this.fontBadgeEl.classList.remove('hidden')
    clearTimeout(this.fontBadgeTimer)
    this.fontBadgeTimer = window.setTimeout(() => {
      if (!this.disposed) this.fontBadgeEl.classList.add('hidden')
    }, 1000)
  }

  private renderExitBanner() {
    const view = exitBannerView(this.exitBannerState, this.info.convId, this.resuming)
    this.exitBannerEl.classList.toggle('hidden', !view.visible)
    this.exitBannerTextEl.textContent = view.message
    this.exitBannerBtn.textContent = view.buttonLabel
    this.exitBannerBtn.disabled = view.disabled
  }

  private renderPermission() {
    const d = formatPermissionButton(this.info.mode, this.info.permissionPolicy)
    this.permBtn.className = d.visible ? `perm-btn ${d.badgeClass}` : 'perm-btn hidden'
    this.permBtn.textContent = d.text
    this.permBtn.title = d.title
  }

  private render() {
    this.bar.style.background = this.info.color
    this.nameEl.textContent = this.info.name
    this.nameEl.title = this.info.name
    this.dirEl.textContent = this.info.dir
    this.dirEl.title = `${this.info.dir}\n点击更改工作目录`
    this.renderPermission()
  }

  private scheduleFit() {
    clearTimeout(this.resizeTimer)
    this.resizeTimer = window.setTimeout(() => {
      if (this.disposed || !this.opened || this.body.clientWidth === 0 || this.body.clientHeight === 0) return
      this.fitAddon.fit()
      const key = `${this.term.cols}x${this.term.rows}`
      if (key !== this.lastSize) {
        this.lastSize = key
        api.resizePane(this.id, this.term.cols, this.term.rows)
      }
    }, 100)
  }
}
