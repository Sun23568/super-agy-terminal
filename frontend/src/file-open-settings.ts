import { api, type FileOpenConfig, type FileOpenMode } from './api'
import { addRules, filterRules, removeRule, setRuleMode } from './file-open-model'
import { trapTab } from './snippet-palette'

function formatError(err: unknown): string {
  if (err instanceof Error) return err.message
  return typeof err === 'string' ? err : String(err)
}

function cloneConfig(cfg: FileOpenConfig): FileOpenConfig {
  return {
    defaultMode: cfg.defaultMode,
    dirMode: cfg.dirMode,
    rules: (cfg.rules ?? []).map((r) => ({ ext: r.ext, mode: r.mode })),
  }
}

function button(label: string, className: string, onClick: (e: MouseEvent) => void): HTMLButtonElement {
  const b = document.createElement('button')
  b.type = 'button'
  b.className = className
  b.textContent = label
  b.onclick = onClick
  return b
}

function createSegmentedToggle(
  leftLabel: string,
  rightLabel: string,
  onPick: (mode: FileOpenMode) => void,
): {
  el: HTMLElement
  leftBtn: HTMLButtonElement
  rightBtn: HTMLButtonElement
  setValue: (mode: FileOpenMode) => void
  setDisabled: (disabled: boolean) => void
} {
  const el = document.createElement('div')
  el.className = 'dir-picker-tabs file-open-seg'
  const leftBtn = button(leftLabel, 'dir-picker-tab', () => onPick('vscode'))
  const rightBtn = button(rightLabel, 'dir-picker-tab', () => onPick('system'))
  el.append(leftBtn, rightBtn)
  return {
    el,
    leftBtn,
    rightBtn,
    setValue(mode: FileOpenMode) {
      leftBtn.classList.toggle('active', mode === 'vscode')
      rightBtn.classList.toggle('active', mode === 'system')
      leftBtn.setAttribute('aria-pressed', String(mode === 'vscode'))
      rightBtn.setAttribute('aria-pressed', String(mode === 'system'))
    },
    setDisabled(disabled: boolean) {
      leftBtn.disabled = disabled
      rightBtn.disabled = disabled
    },
  }
}

/** Ctrl+Shift+,: modal dialog for configuring default and per-extension file open modes. */
export class FileOpenSettings {
  readonly el: HTMLElement
  private dialog: HTMLElement
  private defaultToggle: ReturnType<typeof createSegmentedToggle>
  private dirToggle: ReturnType<typeof createSegmentedToggle>
  private addInput: HTMLInputElement
  private addModeToggle: ReturnType<typeof createSegmentedToggle>
  private addMode: FileOpenMode = 'system'
  private addBtn: HTMLButtonElement
  private filterInput: HTMLInputElement
  private listEl: HTMLElement
  private errorEl: HTMLElement
  private resetBtn: HTMLButtonElement

  private config: FileOpenConfig = { defaultMode: 'vscode', dirMode: 'vscode', rules: [] }
  private committed: FileOpenConfig = { defaultMode: 'vscode', dirMode: 'vscode', rules: [] }
  private reqSeq = 0
  private saveSeq = 0
  private saveChain: Promise<void> = Promise.resolve()
  private loaded = false
  private loadFailed = false
  private busy = false
  open = false

  constructor(
    private onOpen: () => void,
    private onClose: () => void,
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
    this.dialog.className = 'dir-picker file-open-settings'
    this.dialog.tabIndex = -1
    this.dialog.setAttribute('role', 'dialog')
    this.dialog.setAttribute('aria-modal', 'true')
    this.dialog.setAttribute('aria-label', '打开方式设置')
    this.dialog.addEventListener('keydown', (e) => this.onKeyDown(e))

    const head = document.createElement('div')
    head.className = 'dir-picker-head'
    const title = document.createElement('span')
    title.className = 'dir-picker-title'
    title.textContent = '打开方式设置'
    const close = button('×', 'dir-picker-close', () => this.hide())
    close.setAttribute('aria-label', '关闭')
    close.style.marginLeft = 'auto'
    head.append(title, close)

    const panel = document.createElement('div')
    panel.className = 'dir-picker-panel file-open-panel'

    // Basic settings: default open mode + directory open mode
    const basics = document.createElement('div')
    basics.className = 'file-open-basics'

    const defaultRow = document.createElement('div')
    defaultRow.className = 'file-open-row'
    const defaultMeta = document.createElement('div')
    defaultMeta.className = 'file-open-row-meta'
    const defaultLabel = document.createElement('div')
    defaultLabel.className = 'file-open-row-label'
    defaultLabel.textContent = '默认打开方式'
    const defaultHint = document.createElement('div')
    defaultHint.className = 'snippet-hint'
    defaultHint.textContent = '未命中下方后缀规则的普通文件使用此方式，带行号路径固定走 VS Code'
    defaultMeta.append(defaultLabel, defaultHint)
    this.defaultToggle = createSegmentedToggle('VS Code', '系统默认程序', (mode) => {
      if (!this.canMutate() || this.config.defaultMode === mode) return
      this.commitConfig({ ...cloneConfig(this.config), defaultMode: mode })
    })
    defaultRow.append(defaultMeta, this.defaultToggle.el)

    const dirRow = document.createElement('div')
    dirRow.className = 'file-open-row'
    const dirLabel = document.createElement('div')
    dirLabel.className = 'file-open-row-label'
    dirLabel.textContent = '文件夹打开方式'
    this.dirToggle = createSegmentedToggle('VS Code', '资源管理器', (mode) => {
      if (!this.canMutate() || this.config.dirMode === mode) return
      this.commitConfig({ ...cloneConfig(this.config), dirMode: mode })
    })
    dirRow.append(dirLabel, this.dirToggle.el)

    basics.append(defaultRow, dirRow)

    // Extension rules section
    const rulesSection = document.createElement('div')
    rulesSection.className = 'file-open-rules-section'

    const rulesHead = document.createElement('div')
    rulesHead.className = 'file-open-section-head'
    const rulesTitle = document.createElement('span')
    rulesTitle.className = 'file-open-row-label'
    rulesTitle.textContent = '按后缀覆盖规则'
    this.filterInput = document.createElement('input')
    this.filterInput.className = 'dir-picker-input file-open-filter'
    this.filterInput.placeholder = '筛选已配置后缀…'
    this.filterInput.setAttribute('aria-label', '筛选已配置后缀')
    this.filterInput.addEventListener('input', () => this.renderList())
    rulesHead.append(rulesTitle, this.filterInput)

    const addRow = document.createElement('div')
    addRow.className = 'dir-picker-add-row'
    this.addInput = document.createElement('input')
    this.addInput.className = 'dir-picker-input'
    this.addInput.placeholder = '输入后缀，如 csv、md（多个用逗号或空格分隔）'
    this.addInput.setAttribute('aria-label', '新增后缀')
    this.addInput.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && !e.isComposing) {
        e.preventDefault()
        this.submitAdd()
      }
    })
    this.addModeToggle = createSegmentedToggle('VS Code', '系统默认程序', (mode) => {
      this.addMode = mode
      this.addModeToggle.setValue(mode)
    })
    this.addModeToggle.setValue(this.addMode)
    this.addBtn = button('添加', 'dir-picker-btn primary', () => this.submitAdd())
    addRow.append(this.addInput, this.addModeToggle.el, this.addBtn)

    this.errorEl = document.createElement('div')
    this.errorEl.className = 'dir-picker-error hidden'

    this.listEl = document.createElement('div')
    this.listEl.className = 'dir-picker-list file-open-list'

    rulesSection.append(rulesHead, addRow, this.errorEl, this.listEl)

    // Footer
    const foot = document.createElement('div')
    foot.className = 'dir-picker-actions file-open-foot'
    const safety = document.createElement('span')
    safety.className = 'snippet-hint'
    safety.textContent = '脚本固定用 VS Code，可执行文件禁止用系统默认程序运行'
    this.resetBtn = button('恢复默认', 'dir-picker-btn', () => this.resetDefaults())
    foot.append(safety, this.resetBtn)

    panel.append(basics, rulesSection, foot)
    this.dialog.append(head, panel)
    this.el.append(this.dialog)
  }

  toggle() {
    if (this.open) this.hide()
    else this.show()
  }

  show() {
    const wasOpen = this.open
    this.open = true
    this.loaded = false
    this.loadFailed = false
    this.busy = false
    this.addInput.value = ''
    this.filterInput.value = ''
    this.setError('')
    this.el.classList.remove('hidden')
    this.setControlsDisabled(true)
    this.listEl.innerHTML = '<div class="dir-picker-empty">加载中…</div>'
    if (!wasOpen) this.onOpen()
    this.dialog.focus()

    const seq = ++this.reqSeq
    this.saveChain
      .catch(() => {})
      .then(() => {
        if (!this.open || seq !== this.reqSeq) return null
        return api.getFileOpenConfig()
      })
      .then((cfg) => {
        if (!cfg || !this.open || seq !== this.reqSeq) return
        this.config = cloneConfig(cfg)
        this.committed = cloneConfig(cfg)
        this.loaded = true
        this.loadFailed = false
        this.setControlsDisabled(false)
        this.renderAll()
        this.addInput.focus()
      })
      .catch((err) => {
        if (!this.open || seq !== this.reqSeq) return
        this.loaded = false
        this.loadFailed = true
        this.setControlsDisabled(true)
        this.setError(`加载配置失败：${formatError(err)}`)
        this.listEl.innerHTML = '<div class="dir-picker-empty">无法加载当前配置，请关闭后重试</div>'
      })
  }

  hide() {
    if (!this.open) return
    this.open = false
    this.reqSeq++
    this.el.classList.add('hidden')
    this.onClose()
  }

  private canMutate(): boolean {
    return this.loaded && !this.loadFailed && !this.busy
  }

  private setControlsDisabled(disabled: boolean) {
    this.defaultToggle.setDisabled(disabled)
    this.dirToggle.setDisabled(disabled)
    this.addInput.disabled = disabled
    this.addModeToggle.setDisabled(disabled)
    this.addBtn.disabled = disabled
    this.filterInput.disabled = disabled
    this.resetBtn.disabled = disabled
  }

  private setError(msg: string) {
    this.errorEl.textContent = msg
    this.errorEl.classList.toggle('hidden', !msg)
  }

  private renderAll() {
    this.defaultToggle.setValue(this.config.defaultMode)
    this.dirToggle.setValue(this.config.dirMode)
    this.renderList()
  }

  private renderList() {
    if (!this.loaded) return
    const prevScroll = this.listEl.scrollTop
    const active = document.activeElement as HTMLElement | null
    const wasFocusedInList = Boolean(active && this.listEl.contains(active))
    const prevExt = wasFocusedInList ? active?.getAttribute('data-ext') ?? null : null
    const prevRole = wasFocusedInList ? active?.getAttribute('data-role') ?? null : null
    const prevIdxAttr = wasFocusedInList ? active?.getAttribute('data-idx') ?? null : null
    const prevIdx = prevIdxAttr !== null ? Number(prevIdxAttr) : -1

    this.listEl.replaceChildren()
    const visible = filterRules(this.config.rules, this.filterInput.value)
    if (visible.length === 0) {
      const empty = document.createElement('div')
      empty.className = 'dir-picker-empty'
      empty.textContent =
        this.config.rules.length === 0
          ? '暂无后缀规则，所有普通文件将按上方默认打开方式打开'
          : '未找到匹配的后缀'
      this.listEl.append(empty)
      this.listEl.scrollTop = prevScroll
      if (wasFocusedInList) {
        this.addInput.focus()
      }
      return
    }

    let exactFocusTarget: HTMLElement | null = null
    const fallbackDelButtons: HTMLButtonElement[] = []

    for (let i = 0; i < visible.length; i++) {
      const rule = visible[i]
      const row = document.createElement('div')
      row.className = 'file-open-rule-item'
      const extEl = document.createElement('span')
      extEl.className = 'file-open-ext'
      extEl.textContent = `.${rule.ext}`
      const seg = createSegmentedToggle('VS Code', '系统默认程序', (mode) => {
        if (!this.canMutate() || rule.mode === mode) return
        const res = setRuleMode(this.config.rules, rule.ext, mode)
        if (res.error) {
          this.setError(res.error)
          return
        }
        this.commitConfig({ ...cloneConfig(this.config), rules: res.rules })
      })
      seg.setValue(rule.mode)
      seg.setDisabled(this.busy)
      seg.leftBtn.setAttribute('data-ext', rule.ext)
      seg.leftBtn.setAttribute('data-role', 'vscode')
      seg.leftBtn.setAttribute('data-idx', String(i))
      seg.rightBtn.setAttribute('data-ext', rule.ext)
      seg.rightBtn.setAttribute('data-role', 'system')
      seg.rightBtn.setAttribute('data-idx', String(i))

      const del = button('删除', 'file-open-del', () => {
        if (!this.canMutate()) return
        const nextRules = removeRule(this.config.rules, rule.ext)
        this.commitConfig({ ...cloneConfig(this.config), rules: nextRules })
      })
      del.disabled = this.busy
      del.setAttribute('data-ext', rule.ext)
      del.setAttribute('data-role', 'delete')
      del.setAttribute('data-idx', String(i))
      fallbackDelButtons.push(del)

      if (wasFocusedInList && prevExt === rule.ext) {
        if (prevRole === 'vscode') exactFocusTarget = seg.leftBtn
        else if (prevRole === 'system') exactFocusTarget = seg.rightBtn
        else if (prevRole === 'delete') exactFocusTarget = del
      }

      row.append(extEl, seg.el, del)
      this.listEl.append(row)
    }

    this.listEl.scrollTop = prevScroll
    if (wasFocusedInList) {
      if (exactFocusTarget) {
        exactFocusTarget.focus()
      } else if (fallbackDelButtons.length > 0) {
        const clamped = Math.max(0, Math.min(prevIdx >= 0 ? prevIdx : 0, fallbackDelButtons.length - 1))
        fallbackDelButtons[clamped].focus()
      } else {
        this.addInput.focus()
      }
    }
  }

  private submitAdd() {
    if (!this.canMutate()) return
    const res = addRules(this.config.rules, this.addInput.value, this.addMode)
    if (res.error) {
      this.setError(res.error)
      return
    }
    this.addInput.value = ''
    this.commitConfig({ ...cloneConfig(this.config), rules: res.rules })
  }

  private commitConfig(next: FileOpenConfig) {
    this.setError('')
    this.config = cloneConfig(next)
    this.renderAll()
    const payload = cloneConfig(next)
    const openSeq = this.reqSeq
    const mutationSeq = ++this.saveSeq
    this.saveChain = this.saveChain
      .catch(() => {})
      .then(async () => {
        try {
          const saved = await api.saveFileOpenConfig(payload)
          this.committed = cloneConfig(saved)
          if (this.open && this.loaded && openSeq === this.reqSeq && mutationSeq === this.saveSeq) {
            this.config = cloneConfig(saved)
            this.renderAll()
          }
        } catch (err) {
          if (this.open && this.loaded && openSeq === this.reqSeq && mutationSeq === this.saveSeq) {
            this.config = cloneConfig(this.committed)
            this.renderAll()
            this.setError(`保存失败：${formatError(err)}`)
          }
        }
      })
  }

  private resetDefaults() {
    if (!this.canMutate()) return
    this.setError('')
    this.busy = true
    this.setControlsDisabled(true)
    this.renderList()
    const openSeq = this.reqSeq
    const mutationSeq = ++this.saveSeq
    this.saveChain = this.saveChain
      .catch(() => {})
      .then(async () => {
        try {
          const resetCfg = await api.resetFileOpenConfig()
          this.committed = cloneConfig(resetCfg)
          if (this.open && this.loaded && openSeq === this.reqSeq && mutationSeq === this.saveSeq) {
            this.config = cloneConfig(resetCfg)
            this.filterInput.value = ''
          }
        } catch (err) {
          if (this.open && this.loaded && openSeq === this.reqSeq && mutationSeq === this.saveSeq) {
            this.config = cloneConfig(this.committed)
            this.setError(`恢复默认失败：${formatError(err)}`)
          }
        } finally {
          if (openSeq === this.reqSeq) {
            this.busy = false
            if (this.open && this.loaded) {
              this.setControlsDisabled(false)
              this.renderAll()
            }
          }
        }
      })
  }

  private onKeyDown(e: KeyboardEvent) {
    if (e.key === 'Tab') {
      e.preventDefault()
      trapTab(this.dialog, e.shiftKey)
    }
  }
}
