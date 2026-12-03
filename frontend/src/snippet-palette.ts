import { api, type Snippet } from './api'
import { clampIndex, filterSnippets, titleFromText } from './snippet-model'

function formatError(err: unknown): string {
  if (err instanceof Error) return err.message
  return String(err)
}

function button(label: string, className: string, onClick: (e: MouseEvent) => void): HTMLButtonElement {
  const b = document.createElement('button')
  b.type = 'button'
  b.className = className
  b.textContent = label
  b.onclick = onClick
  return b
}

/** Keeps Tab / Shift+Tab focus cycling inside a dialog. */
export function trapTab(container: HTMLElement, reverse: boolean) {
  const focusables: HTMLElement[] = []
  container
    .querySelectorAll<HTMLElement>('button:not([disabled]), input:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])')
    .forEach((el) => {
      if (el.closest('.hidden')) return
      const style = window.getComputedStyle(el)
      if (style.display === 'none' || style.visibility === 'hidden') return
      focusables.push(el)
    })
  if (focusables.length === 0) {
    container.focus()
    return
  }
  const idx = focusables.indexOf(document.activeElement as HTMLElement)
  const next = reverse ? (idx <= 0 ? focusables.length - 1 : idx - 1) : idx === -1 || idx >= focusables.length - 1 ? 0 : idx + 1
  focusables[next].focus()
}

/** Ctrl+Shift+P: searchable list of saved prompts sent to the focused pane. */
export class SnippetPalette {
  readonly el: HTMLElement
  private dialog: HTMLElement
  private listView: HTMLElement
  private editView: HTMLElement
  private searchInput: HTMLInputElement
  private listEl: HTMLElement
  private titleInput: HTMLInputElement
  private textInput: HTMLTextAreaElement
  private errorEl: HTMLElement

  private snippets: Snippet[] = []
  private filtered: Snippet[] = []
  private activeIndex = 0
  private editing: number | null = null // index into snippets; null = new snippet
  private reqSeq = 0
  private saveChain: Promise<void> = Promise.resolve()
  /** True only after listSnippets succeeded in the current open; edits are blocked until then. */
  private loaded = false
  private loadFailed = false
  private addBtn!: HTMLButtonElement
  open = false

  constructor(
    private onSend: (text: string, submit: boolean) => void,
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
    this.dialog.className = 'dir-picker snippet-palette'
    this.dialog.tabIndex = -1
    this.dialog.setAttribute('role', 'dialog')
    this.dialog.setAttribute('aria-modal', 'true')
    this.dialog.setAttribute('aria-label', '指令面板')
    this.dialog.addEventListener('keydown', (e) => this.onKeyDown(e))

    const head = document.createElement('div')
    head.className = 'dir-picker-head'
    const title = document.createElement('span')
    title.className = 'dir-picker-title'
    title.textContent = '指令面板'
    const close = button('×', 'dir-picker-close', () => this.hide())
    close.setAttribute('aria-label', '关闭')
    close.style.marginLeft = 'auto'
    head.append(title, close)

    // List view
    this.listView = document.createElement('div')
    this.listView.className = 'dir-picker-panel'
    this.searchInput = document.createElement('input')
    this.searchInput.className = 'dir-picker-input'
    this.searchInput.placeholder = '搜索指令标题或内容'
    this.searchInput.spellcheck = false
    this.searchInput.addEventListener('input', () => {
      this.activeIndex = 0
      this.applyFilter()
    })
    this.listEl = document.createElement('div')
    this.listEl.className = 'dir-picker-list'
    const footer = document.createElement('div')
    footer.className = 'dir-picker-actions'
    const hint = document.createElement('span')
    hint.className = 'snippet-hint'
    hint.textContent = 'Enter 发送并回车，Shift+Enter 只填入'
    this.addBtn = button('新增指令', 'dir-picker-btn', () => this.startEdit(null))
    footer.append(this.addBtn, hint)
    this.listView.append(this.searchInput, this.listEl, footer)

    // Edit view
    this.editView = document.createElement('div')
    this.editView.className = 'dir-picker-panel hidden'
    this.titleInput = document.createElement('input')
    this.titleInput.className = 'dir-picker-input'
    this.titleInput.placeholder = '标题（留空则取内容首行）'
    this.titleInput.spellcheck = false
    this.titleInput.addEventListener('keydown', (e) => {
      if (e.isComposing) return
      if (e.key === 'Enter') {
        e.preventDefault()
        this.textInput.focus()
      }
    })
    this.textInput = document.createElement('textarea')
    this.textInput.className = 'dir-picker-input snippet-text'
    this.textInput.placeholder = '指令内容，Ctrl+Enter 保存'
    this.textInput.spellcheck = false
    this.textInput.rows = 8
    this.textInput.addEventListener('keydown', (e) => {
      if (e.isComposing) return
      if (e.key === 'Enter' && e.ctrlKey && !e.shiftKey) {
        e.preventDefault()
        void this.commitEdit()
      }
    })
    const editActions = document.createElement('div')
    editActions.className = 'dir-picker-actions'
    const editBtns = document.createElement('div')
    editBtns.className = 'snippet-btns'
    editBtns.append(
      button('取消', 'dir-picker-btn', () => this.showList()),
      button('保存', 'dir-picker-btn primary', () => void this.commitEdit()),
    )
    editActions.append(document.createElement('span'), editBtns)
    this.editView.append(this.titleInput, this.textInput, editActions)

    this.errorEl = document.createElement('div')
    this.errorEl.className = 'dir-picker-error snippet-error hidden'

    this.dialog.append(head, this.listView, this.editView, this.errorEl)
    this.el.append(this.dialog)
  }

  toggle() {
    this.open ? this.hide() : this.show()
  }

  show() {
    if (this.open) return
    this.open = true
    this.el.classList.remove('hidden')
    this.onOpen()
    this.setError('')
    this.searchInput.value = ''
    this.activeIndex = 0
    this.snippets = []
    this.setLoaded(false, false)
    this.showList()
    void this.load()
  }

  private setLoaded(loaded: boolean, failed: boolean) {
    this.loaded = loaded
    this.loadFailed = failed
    this.addBtn.disabled = !loaded
  }

  hide() {
    if (!this.open) return
    this.open = false
    this.el.classList.add('hidden')
    this.onClose()
  }

  /** Esc: leave the edit view first, then close. */
  escape() {
    if (!this.editView.classList.contains('hidden')) this.showList()
    else this.hide()
  }

  private async load() {
    const seq = ++this.reqSeq
    try {
      await this.saveChain // read after any save from a previous open has finished
      const list = (await api.listSnippets()) || []
      if (seq !== this.reqSeq) return
      this.snippets = list
      this.setLoaded(true, false)
    } catch (err) {
      if (seq !== this.reqSeq) return
      this.snippets = []
      this.setLoaded(false, true)
      this.setError(`读取指令失败：${formatError(err)}`)
    }
    this.applyFilter()
  }

  private persist() {
    if (!this.loaded) return // never overwrite the file with a list that was not loaded
    const copy = this.snippets.map((s) => ({ ...s }))
    this.saveChain = this.saveChain
      .then(() => api.saveSnippets(copy))
      .then(
        () => {
          if (this.open) this.setError('')
        },
        (err) => this.setError(`保存指令失败：${formatError(err)}`),
      )
  }

  private setError(msg: string) {
    this.errorEl.textContent = msg
    this.errorEl.classList.toggle('hidden', !msg)
  }

  private showList() {
    this.editing = null
    this.editView.classList.add('hidden')
    this.listView.classList.remove('hidden')
    this.applyFilter()
    this.searchInput.focus()
  }

  private startEdit(index: number | null) {
    if (!this.loaded) return
    this.editing = index
    const s = index === null ? undefined : this.snippets[index]
    this.titleInput.value = s?.title ?? ''
    this.textInput.value = s?.text ?? ''
    this.listView.classList.add('hidden')
    this.editView.classList.remove('hidden')
    ;(s ? this.textInput : this.titleInput).focus()
  }

  private async commitEdit() {
    if (!this.loaded) return
    const text = this.textInput.value
    if (!text.trim()) {
      this.setError('指令内容为空')
      this.textInput.focus()
      return
    }
    const snippet = { title: this.titleInput.value.trim() || titleFromText(text), text }
    if (this.editing !== null && this.editing < this.snippets.length) this.snippets[this.editing] = snippet
    else this.snippets.push(snippet)
    this.setError('')
    this.persist()
    this.showList()
    const idx = this.filtered.indexOf(snippet)
    if (idx >= 0) {
      this.activeIndex = idx
      this.syncActive(true)
    }
  }

  private remove(s: Snippet) {
    if (!this.loaded) return
    const idx = this.snippets.indexOf(s)
    if (idx < 0) return
    this.snippets.splice(idx, 1)
    this.persist()
    this.applyFilter()
    this.searchInput.focus()
  }

  private applyFilter() {
    this.filtered = filterSnippets(this.snippets, this.searchInput.value)
    this.activeIndex = clampIndex(this.activeIndex, this.filtered.length)
    this.renderList()
  }

  private send(s: Snippet | undefined, submit: boolean) {
    if (!s) return
    this.hide()
    this.onSend(s.text, submit)
  }

  private onKeyDown(e: KeyboardEvent) {
    if (e.key === 'Tab') {
      e.preventDefault()
      e.stopPropagation()
      trapTab(this.dialog, e.shiftKey)
      return
    }
    if (!this.listView.classList.contains('hidden') && (e.target === this.searchInput || e.target === this.dialog)) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        e.stopPropagation()
        if (this.filtered.length === 0) return
        const delta = e.key === 'ArrowDown' ? 1 : -1
        this.activeIndex = (this.activeIndex + delta + this.filtered.length) % this.filtered.length
        this.syncActive(true)
        return
      }
      if (e.key === 'Enter' && !e.ctrlKey && !e.altKey && !e.metaKey && !e.isComposing) {
        e.preventDefault()
        e.stopPropagation()
        this.send(this.filtered[this.activeIndex], !e.shiftKey)
      }
    }
  }

  private syncActive(scroll: boolean) {
    this.listEl.querySelectorAll<HTMLElement>('.dir-picker-item').forEach((row, idx) => {
      const active = idx === this.activeIndex
      row.classList.toggle('active', active)
      if (active && scroll) row.scrollIntoView?.({ block: 'nearest' })
    })
  }

  private renderList() {
    this.listEl.replaceChildren()
    if (!this.loaded) {
      const empty = document.createElement('div')
      empty.className = 'dir-picker-empty'
      empty.textContent = this.loadFailed ? '加载失败，请重新打开' : '正在加载…'
      this.listEl.append(empty)
      return
    }
    if (this.filtered.length === 0) {
      const empty = document.createElement('div')
      empty.className = 'dir-picker-empty'
      empty.textContent = this.snippets.length === 0 ? '还没有保存的指令，点「新增指令」添加' : '没有匹配的指令'
      this.listEl.append(empty)
      return
    }
    this.filtered.forEach((s, idx) => {
      const row = document.createElement('div')
      row.className = idx === this.activeIndex ? 'dir-picker-item active' : 'dir-picker-item'
      row.title = s.text
      row.onclick = (e) => this.send(s, !e.shiftKey)

      const main = document.createElement('div')
      main.className = 'dir-picker-item-main'
      const label = document.createElement('div')
      label.className = 'dir-picker-label'
      label.textContent = s.title || titleFromText(s.text)
      const preview = document.createElement('div')
      preview.className = 'dir-picker-path'
      preview.textContent = s.text.replace(/\s+/g, ' ')
      main.append(label, preview)

      const edit = button('编辑', 'dir-picker-remove snippet-edit', (e) => {
        e.stopPropagation()
        this.startEdit(this.snippets.indexOf(s))
      })
      const del = button('删除', 'dir-picker-remove', (e) => {
        e.stopPropagation()
        this.remove(s)
      })
      row.append(main, edit, del)
      this.listEl.append(row)
    })
  }
}
