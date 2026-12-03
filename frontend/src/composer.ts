import { api } from './api'
import { titleFromText } from './snippet-model'
import { trapTab } from './snippet-palette'

/** Ctrl+Shift+I: multi-line input box anchored to the bottom of a pane. */
export class Composer {
  readonly el: HTMLElement
  private box: HTMLElement
  private input: HTMLTextAreaElement
  private saveBtn: HTMLButtonElement
  private drafts = new Map<string, string>()
  paneId: string | null = null
  open = false
  private sending = false
  private saving = false

  constructor(
    private opts: {
      rectOf: (paneId: string) => DOMRect | null
      send: (paneId: string, text: string) => Promise<boolean>
      toast: (msg: string, kind?: 'error' | 'info') => void
      onOpen: () => void
      onClose: () => void
    },
  ) {
    this.el = document.createElement('div')
    this.el.className = 'composer-backdrop hidden'
    this.el.addEventListener('mousedown', (e) => {
      if (e.target === this.el) {
        e.preventDefault()
        this.hide()
      }
    })

    this.box = document.createElement('div')
    this.box.className = 'composer'
    this.box.tabIndex = -1
    this.box.setAttribute('role', 'dialog')
    this.box.setAttribute('aria-modal', 'true')
    this.box.setAttribute('aria-label', '多行输入')
    this.box.addEventListener('keydown', (e) => {
      if (e.key === 'Tab') {
        e.preventDefault()
        e.stopPropagation()
        trapTab(this.box, e.shiftKey)
      }
    })

    this.input = document.createElement('textarea')
    this.input.className = 'composer-input'
    this.input.placeholder = '输入多行内容，Ctrl+Enter 发送，Esc 关闭（草稿会保留）'
    this.input.spellcheck = false
    this.input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && e.ctrlKey && !e.shiftKey && !e.altKey && !e.isComposing) {
        e.preventDefault()
        e.stopPropagation()
        void this.submit()
      }
    })

    const bar = document.createElement('div')
    bar.className = 'composer-bar'
    const hint = document.createElement('span')
    hint.className = 'snippet-hint'
    hint.textContent = 'Ctrl+Enter 发送并回车'
    this.saveBtn = document.createElement('button')
    this.saveBtn.type = 'button'
    this.saveBtn.className = 'dir-picker-btn'
    this.saveBtn.textContent = '存为指令'
    this.saveBtn.onclick = () => void this.saveAsSnippet()
    const send = document.createElement('button')
    send.type = 'button'
    send.className = 'dir-picker-btn primary'
    send.textContent = '发送'
    send.onclick = () => void this.submit()
    const btns = document.createElement('div')
    btns.className = 'snippet-btns'
    btns.append(this.saveBtn, send)
    bar.append(hint, btns)

    this.box.append(this.input, bar)
    this.el.append(this.box)
    window.addEventListener('resize', () => this.position())
  }

  toggle(paneId: string) {
    this.open ? this.hide() : this.show(paneId)
  }

  show(paneId: string) {
    if (this.open) return
    this.paneId = paneId
    this.open = true
    this.input.value = this.drafts.get(paneId) ?? ''
    this.el.classList.remove('hidden')
    this.position()
    this.opts.onOpen()
    this.input.focus()
    this.input.setSelectionRange(this.input.value.length, this.input.value.length)
  }

  /** Closes the box and keeps the current text as the pane's draft. */
  hide() {
    if (!this.open) return
    if (this.paneId) {
      const text = this.input.value
      if (text) this.drafts.set(this.paneId, text)
      else this.drafts.delete(this.paneId)
    }
    this.close()
  }

  /** Pane exited: drop its draft and close the box if it targets that pane. */
  paneClosed(paneId: string) {
    this.drafts.delete(paneId)
    if (this.open && this.paneId === paneId) {
      this.input.value = ''
      this.close()
    }
  }

  private close() {
    this.open = false
    this.paneId = null
    this.el.classList.add('hidden')
    this.opts.onClose()
  }

  private position() {
    if (!this.open || !this.paneId) return
    const r = this.opts.rectOf(this.paneId)
    if (!r) return
    const margin = 8
    this.box.style.left = `${r.left + margin}px`
    this.box.style.width = `${Math.max(240, r.width - margin * 2)}px`
    this.box.style.bottom = `${Math.max(0, window.innerHeight - r.bottom) + margin}px`
    this.box.style.maxHeight = `${Math.max(120, r.height - margin * 2)}px`
  }

  private async submit() {
    const id = this.paneId
    const text = this.input.value
    if (!id || !text.trim() || this.sending) return
    // Keep text and draft until the send succeeds.
    this.sending = true
    this.input.readOnly = true
    let ok = false
    try {
      ok = await this.opts.send(id, text)
    } catch (err) {
      this.opts.toast(`发送失败：${err instanceof Error ? err.message : String(err)}`)
      if (this.open && this.paneId === id) this.input.focus()
      else this.drafts.set(id, text)
      return
    } finally {
      this.sending = false
      this.input.readOnly = false
    }
    if (!ok) {
      this.opts.toast('格子已关闭')
      this.paneClosed(id)
      return
    }
    this.drafts.delete(id)
    if (this.open && this.paneId === id) {
      this.input.value = ''
      this.close()
    }
  }

  private async saveAsSnippet() {
    if (this.saving) return
    const text = this.input.value
    if (!text.trim()) {
      this.opts.toast('内容为空，没有保存')
      return
    }
    this.saving = true
    this.saveBtn.disabled = true
    try {
      const list = (await api.listSnippets()) || []
      list.push({ title: titleFromText(text), text })
      await api.saveSnippets(list)
      this.opts.toast('已存为指令', 'info')
    } catch (err) {
      this.opts.toast(`保存指令失败：${err instanceof Error ? err.message : String(err)}`)
    } finally {
      this.saving = false
      this.saveBtn.disabled = false
    }
    if (this.open) this.input.focus()
  }
}
