import { api, type Mode, type TerminalMode } from './api'
import {
  clampActiveIndex,
  dirPickerLabels,
  filterDirItems,
  moveActiveIndex,
  toDirItems,
  type DirItem,
  type DirPickerPurpose,
  type PickerMode,
} from './dir-picker-model'
import { plainTerminalLabel } from './terminal-mode'

export type DirPickerLaunchChoice = {
  terminal: TerminalMode
  mode: Mode
}

export type DirPickerShowOpts = {
  purpose?: DirPickerPurpose
  defaultTerminal?: TerminalMode
  defaultPaneMode?: Mode
  onPick?: (dir: string, choice: DirPickerLaunchChoice) => void
}

function formatError(err: unknown): string {
  if (err instanceof Error) return err.message
  return String(err)
}

export class DirPicker {
  readonly el: HTMLElement
  private dialog: HTMLElement
  private titleEl: HTMLElement
  private launchBar: HTMLElement
  private termPSBtn: HTMLButtonElement
  private termWSLBtn: HTMLButtonElement
  private kindAgyBtn: HTMLButtonElement
  private kindPlainBtn: HTMLButtonElement
  private recentTab: HTMLButtonElement
  private addTab: HTMLButtonElement
  private recentPanel: HTMLElement
  private addPanel: HTMLElement
  private filterInput: HTMLInputElement
  private listEl: HTMLElement
  private pathInput: HTMLInputElement
  private openBtn: HTMLButtonElement
  private browseBtn: HTMLButtonElement
  private errorEl: HTMLElement

  private mode: PickerMode = 'recent'
  private purpose: DirPickerPurpose = 'new'
  private selectedTerminal: TerminalMode = 'powershell'
  private selectedPaneMode: Mode = 'agy'
  private customPick: ((dir: string, choice: DirPickerLaunchChoice) => void) | null = null
  private allItems: DirItem[] = []
  private filtered: DirItem[] = []
  private activeIndex = -1
  private reqSeq = 0
  private submitting = false
  private browsing = false
  open = false

  constructor(
    private onPick: (dir: string, choice: DirPickerLaunchChoice) => void,
    private onClose: () => void,
    private onOpen?: () => void,
  ) {
    this.el = document.createElement('div')
    this.el.className = 'dir-picker-backdrop hidden'
    this.el.addEventListener('mousedown', (e) => {
      if (e.target === this.el) {
        e.preventDefault()
        this.hide()
      }
    })

    this.dialog = document.createElement('div')
    this.dialog.className = 'dir-picker'
    this.dialog.tabIndex = -1
    this.dialog.setAttribute('role', 'dialog')
    this.dialog.setAttribute('aria-modal', 'true')
    this.dialog.setAttribute('aria-label', '选择目录')
    this.dialog.addEventListener('keydown', (e) => this.onDialogKeyDown(e))

    // Header
    const head = document.createElement('div')
    head.className = 'dir-picker-head'

    const title = document.createElement('span')
    title.className = 'dir-picker-title'
    title.textContent = '选择目录'
    this.titleEl = title

    const tabs = document.createElement('div')
    tabs.className = 'dir-picker-tabs'
    tabs.setAttribute('role', 'tablist')

    this.recentTab = document.createElement('button')
    this.recentTab.type = 'button'
    this.recentTab.className = 'dir-picker-tab'
    this.recentTab.setAttribute('role', 'tab')
    this.recentTab.textContent = '打开过'
    this.recentTab.onclick = () => this.setMode('recent')

    this.addTab = document.createElement('button')
    this.addTab.type = 'button'
    this.addTab.className = 'dir-picker-tab'
    this.addTab.setAttribute('role', 'tab')
    this.addTab.textContent = '新增'
    this.addTab.onclick = () => this.setMode('add')

    tabs.append(this.recentTab, this.addTab)

    const closeBtn = document.createElement('button')
    closeBtn.type = 'button'
    closeBtn.className = 'dir-picker-close'
    closeBtn.textContent = '×'
    closeBtn.title = '关闭 (Esc)'
    closeBtn.onclick = () => this.hide()

    head.append(title, tabs, closeBtn)

    // Launch options bar (shown when creating a new pane)
    this.launchBar = document.createElement('div')
    this.launchBar.className = 'dir-picker-launch'

    const termSeg = document.createElement('div')
    termSeg.className = 'dir-picker-tabs dir-picker-seg'
    this.termPSBtn = document.createElement('button')
    this.termPSBtn.type = 'button'
    this.termPSBtn.className = 'dir-picker-tab'
    this.termPSBtn.textContent = 'PowerShell'
    this.termPSBtn.onclick = () => this.setLaunchChoice('powershell', this.selectedPaneMode)
    this.termWSLBtn = document.createElement('button')
    this.termWSLBtn.type = 'button'
    this.termWSLBtn.className = 'dir-picker-tab'
    this.termWSLBtn.textContent = 'WSL'
    this.termWSLBtn.onclick = () => this.setLaunchChoice('wsl', this.selectedPaneMode)
    termSeg.append(this.termPSBtn, this.termWSLBtn)

    const kindSeg = document.createElement('div')
    kindSeg.className = 'dir-picker-tabs dir-picker-seg'
    this.kindAgyBtn = document.createElement('button')
    this.kindAgyBtn.type = 'button'
    this.kindAgyBtn.className = 'dir-picker-tab'
    this.kindAgyBtn.textContent = 'agy 会话'
    this.kindAgyBtn.onclick = () => this.setLaunchChoice(this.selectedTerminal, 'agy')
    this.kindPlainBtn = document.createElement('button')
    this.kindPlainBtn.type = 'button'
    this.kindPlainBtn.className = 'dir-picker-tab'
    this.kindPlainBtn.textContent = plainTerminalLabel(this.selectedTerminal)
    this.kindPlainBtn.onclick = () => this.setLaunchChoice(this.selectedTerminal, 'plain')
    kindSeg.append(this.kindAgyBtn, this.kindPlainBtn)

    this.launchBar.append(termSeg, kindSeg)

    // Recent panel
    this.recentPanel = document.createElement('div')
    this.recentPanel.className = 'dir-picker-panel'

    this.filterInput = document.createElement('input')
    this.filterInput.type = 'text'
    this.filterInput.className = 'dir-picker-input'
    this.filterInput.placeholder = '按目录名或路径筛选…'
    this.filterInput.addEventListener('input', () => this.applyFilter())
    this.filterInput.addEventListener('keydown', (e) => {
      if (e.isComposing) return
      if (e.key === 'Enter') {
        e.preventDefault()
        e.stopPropagation()
        this.pickActive()
      }
    })

    this.listEl = document.createElement('div')
    this.listEl.className = 'dir-picker-list'

    this.recentPanel.append(this.filterInput, this.listEl)

    // Add panel
    this.addPanel = document.createElement('div')
    this.addPanel.className = 'dir-picker-panel hidden'

    const addRow = document.createElement('div')
    addRow.className = 'dir-picker-add-row'

    this.pathInput = document.createElement('input')
    this.pathInput.type = 'text'
    this.pathInput.className = 'dir-picker-input'
    this.pathInput.placeholder = '输入或粘贴本地目录路径，例如 D:\\project\\demo'
    this.pathInput.addEventListener('input', () => this.setError(''))
    this.pathInput.addEventListener('keydown', (e) => {
      if (e.isComposing) return
      if (e.key === 'Enter') {
        e.preventDefault()
        e.stopPropagation()
        void this.submitPath()
      }
    })

    this.openBtn = document.createElement('button')
    this.openBtn.type = 'button'
    this.openBtn.className = 'dir-picker-btn primary'
    this.openBtn.textContent = '打开'
    this.openBtn.onclick = () => void this.submitPath()

    addRow.append(this.pathInput, this.openBtn)

    this.errorEl = document.createElement('div')
    this.errorEl.className = 'dir-picker-error hidden'

    const actions = document.createElement('div')
    actions.className = 'dir-picker-actions'

    this.browseBtn = document.createElement('button')
    this.browseBtn.type = 'button'
    this.browseBtn.className = 'dir-picker-btn'
    this.browseBtn.textContent = '浏览文件夹…'
    this.browseBtn.onclick = () => void this.browseDirectory()

    actions.append(this.browseBtn)
    this.addPanel.append(addRow, this.errorEl, actions)

    this.dialog.append(head, this.launchBar, this.recentPanel, this.addPanel)
    this.el.append(this.dialog)
  }

  toggle(opts?: DirPickerShowOpts) {
    const nextPurpose = opts?.purpose ?? 'new'
    if (this.open && this.purpose === nextPurpose) {
      this.hide()
      return
    }
    this.show('recent', opts)
  }

  show(mode: PickerMode = 'recent', opts?: DirPickerShowOpts) {
    const wasOpen = this.open
    this.purpose = opts?.purpose ?? 'new'
    this.customPick = opts?.onPick ?? null
    if (opts?.defaultTerminal) this.selectedTerminal = opts.defaultTerminal
    this.selectedPaneMode = opts?.defaultPaneMode ?? 'agy'
    this.launchBar.classList.toggle('hidden', this.purpose !== 'new')
    this.syncLaunchButtons()
    const labels = dirPickerLabels(this.purpose)
    this.titleEl.textContent = labels.title
    this.dialog.setAttribute('aria-label', labels.title)
    this.openBtn.textContent = labels.submitLabel
    this.open = true
    this.el.classList.remove('hidden')
    if (!wasOpen) this.onOpen?.()
    this.setError('')
    this.filterInput.value = ''
    this.pathInput.value = ''
    this.setMode(mode)
  }

  private setLaunchChoice(terminal: TerminalMode, paneMode: Mode) {
    this.selectedTerminal = terminal
    this.selectedPaneMode = paneMode
    this.syncLaunchButtons()
  }

  private syncLaunchButtons() {
    this.termPSBtn.classList.toggle('active', this.selectedTerminal === 'powershell')
    this.termWSLBtn.classList.toggle('active', this.selectedTerminal === 'wsl')
    this.kindAgyBtn.classList.toggle('active', this.selectedPaneMode === 'agy')
    this.kindPlainBtn.classList.toggle('active', this.selectedPaneMode === 'plain')
    this.kindPlainBtn.textContent = plainTerminalLabel(this.selectedTerminal)
  }

  hide() {
    if (!this.open) return
    this.open = false
    this.customPick = null
    this.el.classList.add('hidden')
    this.onClose()
  }

  async refresh() {
    const seq = ++this.reqSeq
    try {
      const dirs = (await api.listRecentDirs()) || []
      if (seq !== this.reqSeq) return
      this.allItems = toDirItems(dirs)
      this.applyFilter()
    } catch {
      if (seq !== this.reqSeq) return
      this.allItems = []
      this.applyFilter()
    }
  }

  private setMode(mode: PickerMode) {
    this.mode = mode
    this.setError('')
    const isRecent = mode === 'recent'
    this.recentTab.classList.toggle('active', isRecent)
    this.recentTab.setAttribute('aria-selected', String(isRecent))
    this.addTab.classList.toggle('active', !isRecent)
    this.addTab.setAttribute('aria-selected', String(!isRecent))
    this.recentPanel.classList.toggle('hidden', !isRecent)
    this.addPanel.classList.toggle('hidden', isRecent)

    if (isRecent) {
      this.activeIndex = 0
      void this.refresh()
      this.filterInput.focus()
    } else {
      this.pathInput.focus()
    }
  }

  private setError(msg: string) {
    this.errorEl.textContent = msg
    this.errorEl.classList.toggle('hidden', !msg)
  }

  private onDialogKeyDown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      this.hide()
      return
    }
    if (e.key === 'Tab') {
      e.preventDefault()
      e.stopPropagation()
      this.trapTabFocus(e.shiftKey)
      return
    }
    if (this.mode === 'recent') {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        e.stopPropagation()
        this.moveActive(e.key === 'ArrowDown' ? 1 : -1)
        return
      }
      if (e.key === 'Enter' && e.target === this.dialog) {
        e.preventDefault()
        e.stopPropagation()
        this.pickActive()
      }
    }
  }

  private focusableElements(): HTMLElement[] {
    const candidates = this.dialog.querySelectorAll<HTMLElement>(
      'button:not([disabled]), input:not([disabled]), [tabindex]:not([tabindex="-1"])',
    )
    const visible: HTMLElement[] = []
    candidates.forEach((el) => {
      if (el.closest('.hidden')) return
      const style = window.getComputedStyle(el)
      if (style.display === 'none' || style.visibility === 'hidden') return
      visible.push(el)
    })
    return visible
  }

  private trapTabFocus(reverse: boolean) {
    const focusables = this.focusableElements()
    if (focusables.length === 0) {
      this.dialog.focus()
      return
    }
    const active = document.activeElement as HTMLElement | null
    const idx = active ? focusables.indexOf(active) : -1
    const nextIdx = reverse
      ? idx <= 0
        ? focusables.length - 1
        : idx - 1
      : idx === -1 || idx >= focusables.length - 1
        ? 0
        : idx + 1
    focusables[nextIdx].focus()
  }

  private applyFilter() {
    this.filtered = filterDirItems(this.allItems, this.filterInput.value)
    this.activeIndex = clampActiveIndex(this.activeIndex, this.filtered.length)
    this.renderList()
  }

  private moveActive(delta: number) {
    if (this.filtered.length === 0) return
    this.activeIndex = moveActiveIndex(this.activeIndex, delta, this.filtered.length)
    this.syncActiveRow(true)
  }

  private syncActiveRow(scroll: boolean) {
    const rows = this.listEl.querySelectorAll<HTMLElement>('.dir-picker-item')
    rows.forEach((row, idx) => {
      const active = idx === this.activeIndex
      row.classList.toggle('active', active)
      if (active && scroll) {
        row.scrollIntoView?.({ block: 'nearest' })
      }
    })
  }

  private renderList() {
    this.listEl.replaceChildren()
    if (this.allItems.length === 0) {
      const empty = document.createElement('div')
      empty.className = 'dir-picker-empty'
      const text = document.createElement('div')
      text.textContent = '还没有打开过的目录'
      const addBtn = document.createElement('button')
      addBtn.type = 'button'
      addBtn.className = 'dir-picker-btn'
      addBtn.textContent = '去新增目录'
      addBtn.onclick = () => this.setMode('add')
      empty.append(text, addBtn)
      this.listEl.append(empty)
      return
    }
    if (this.filtered.length === 0) {
      const empty = document.createElement('div')
      empty.className = 'dir-picker-empty'
      empty.textContent = '没有匹配的目录'
      this.listEl.append(empty)
      return
    }

    this.filtered.forEach((item, idx) => {
      const row = document.createElement('div')
      row.className = idx === this.activeIndex ? 'dir-picker-item active' : 'dir-picker-item'
      row.onclick = () => this.pickDir(item.path)

      const main = document.createElement('div')
      main.className = 'dir-picker-item-main'

      const label = document.createElement('div')
      label.className = 'dir-picker-label'
      label.textContent = item.label

      const path = document.createElement('div')
      path.className = 'dir-picker-path'
      path.textContent = item.path
      path.title = item.path

      main.append(label, path)

      const removeBtn = document.createElement('button')
      removeBtn.type = 'button'
      removeBtn.className = 'dir-picker-remove'
      removeBtn.textContent = '移除'
      removeBtn.onclick = async (e) => {
        e.stopPropagation()
        try {
          await api.removeRecentDir(item.path)
          this.allItems = this.allItems.filter((entry) => entry.key !== item.key)
          this.applyFilter()
          if (this.open && this.mode === 'recent') this.filterInput.focus()
        } catch {
          // Keep current list when removal fails.
        }
      }

      row.append(main, removeBtn)
      this.listEl.append(row)
    })
  }

  private pickActive() {
    if (this.activeIndex < 0 || this.activeIndex >= this.filtered.length) return
    this.pickDir(this.filtered[this.activeIndex].path)
  }

  private pickDir(dir: string) {
    const handler = this.customPick ?? this.onPick
    const choice: DirPickerLaunchChoice = {
      terminal: this.selectedTerminal,
      mode: this.selectedPaneMode,
    }
    this.hide()
    handler(dir, choice)
  }

  private async submitPath() {
    if (this.submitting) return
    this.submitting = true
    this.openBtn.disabled = true
    this.setError('')
    try {
      const validPath = await api.validateDir(this.pathInput.value)
      if (!this.open) return
      this.pickDir(validPath)
    } catch (err) {
      if (!this.open) return
      this.setError(formatError(err))
      this.pathInput.focus()
    } finally {
      this.submitting = false
      this.openBtn.disabled = false
    }
  }

  private async browseDirectory() {
    if (this.browsing) return
    this.browsing = true
    this.browseBtn.disabled = true
    this.setError('')
    try {
      const dir = await api.pickDirectory()
      if (!this.open) return
      if (dir) {
        this.pickDir(dir)
      } else {
        this.pathInput.focus()
      }
    } catch (err) {
      if (!this.open) return
      this.setError(formatError(err))
      this.pathInput.focus()
    } finally {
      this.browsing = false
      this.browseBtn.disabled = false
    }
  }
}
