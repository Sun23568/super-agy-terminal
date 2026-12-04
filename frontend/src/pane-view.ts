import { Terminal, type IDisposable } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { api, b64ToBytes, type PaneGitPayload, type PaneInfo } from './api'
import { formatBranchDisplay, suppressTitlebarDrag } from './git-branch'
import { actionFor } from './keys'
import { FONT_DEFAULT, accumulateWheel, clampFont, wheelDeltaPx } from './font'
import { STATUS_ENABLED, initialStatus, onKey, onOutput, type StatusState } from './status'
import { createPaneLinks } from './pane-links'

export type PaneHooks = {
  onFocus: (id: string) => void
  onContextMenu: (id: string, x: number, y: number) => void
  onBranchClick?: (id: string, anchor: HTMLElement) => void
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
  private alertEl: HTMLElement
  private dotEl: HTMLElement
  private body: HTMLElement
  private fontBadgeEl: HTMLElement
  private opened = false
  private resizeTimer = 0
  private fontBadgeTimer = 0
  private wheelAcc = 0
  private lastSize = ''
  private observer!: ResizeObserver
  private links: ReturnType<typeof createPaneLinks>
  private linkProvider: IDisposable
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
    this.dirEl.className = 'dir'
    if (STATUS_ENABLED) this.bar.append(this.dotEl)
    this.bar.append(this.nameEl, this.alertEl, this.branchEl, this.dirEl)

    this.body = document.createElement('div')
    this.body.className = 'term'
    this.fontBadgeEl = document.createElement('div')
    this.fontBadgeEl.className = 'font-badge hidden'
    this.el.append(this.bar, this.body, this.fontBadgeEl)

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
        activate: (_e, uri) => {
          void this.links.activateOscLink(uri)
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
    this.links.clear()
    this.linkProvider.dispose()
    this.observer.disconnect()
    this.term.dispose()
    this.el.remove()
  }

  startRename() {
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
      const v = input.value.trim()
      input.replaceWith(this.nameEl)
      this.bar.draggable = true
      if (save && v && v !== this.info.name) {
        api.renamePane(this.id, v)
        this.update({ name: v })
      }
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

  private showFontBadge(size: number) {
    this.fontBadgeEl.textContent = `${size}px`
    this.fontBadgeEl.classList.remove('hidden')
    clearTimeout(this.fontBadgeTimer)
    this.fontBadgeTimer = window.setTimeout(() => {
      if (!this.disposed) this.fontBadgeEl.classList.add('hidden')
    }, 1000)
  }

  private render() {
    this.bar.style.background = this.info.color
    this.nameEl.textContent = this.info.name
    this.dirEl.textContent = this.info.dir
    this.dirEl.title = this.info.dir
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
