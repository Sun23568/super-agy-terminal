import { api } from './api'
import { MAX_CLIPBOARD_IMAGE_BYTES, blobToBase64 } from './clipboard-paste'
import {
  MAX_COMPOSER_ATTACHMENTS,
  canSubmitDraft,
  extractPasteEventImage,
  type ComposerAttachment,
  type ComposerDraft,
} from './composer-model'
import { titleFromText } from './snippet-model'
import { trapTab } from './snippet-palette'
import { loadDraft, saveDraft } from './workspace'

function basenameOf(p: string): string {
  const parts = p.split(/[\\/]/)
  return parts[parts.length - 1] || p
}

/** Ctrl+Shift+I: multi-line input box anchored to the bottom of a pane. */
export class Composer {
  readonly el: HTMLElement
  private box: HTMLElement
  private input: HTMLTextAreaElement
  private attachmentsEl: HTMLElement
  private clearBtn: HTMLButtonElement
  private saveBtn: HTMLButtonElement
  private sendBtn: HTMLButtonElement
  private drafts = new Map<string, ComposerDraft>()
  private draftKeys = new Map<string, string>()
  private draftTimer = 0
  private attachments: ComposerAttachment[] = []
  private attSeq = 0
  private draftSeq = 0
  private pendingPastes = 0
  private sendSeq = 0
  private activeSendPaneId: string | null = null
  paneId: string | null = null
  open = false
  private sending = false
  private saving = false

  constructor(
    private opts: {
      rectOf: (paneId: string) => DOMRect | null
      send: (paneId: string, text: string, attachments: ComposerAttachment[]) => Promise<boolean>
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
    this.input.placeholder = '输入多行内容，支持粘贴图片，Ctrl+Enter 发送，Ctrl+Shift+Backspace 清空，Esc 关闭（草稿会保留）'
    this.input.spellcheck = false
    this.input.addEventListener('input', () => {
      clearTimeout(this.draftTimer)
      this.draftTimer = window.setTimeout(() => this.flushDraft(), 350)
    })
    this.input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && e.ctrlKey && !e.shiftKey && !e.altKey && !e.isComposing) {
        e.preventDefault()
        e.stopPropagation()
        void this.submit()
      }
    })
    this.input.addEventListener('paste', (e) => {
      const img = extractPasteEventImage(e.clipboardData)
      if (!img) return
      e.preventDefault()
      if (this.sending) return
      void this.attachPastedImage(img.mimeType, img.file)
    })

    this.attachmentsEl = document.createElement('div')
    this.attachmentsEl.className = 'composer-attachments hidden'

    const bar = document.createElement('div')
    bar.className = 'composer-bar'
    const hint = document.createElement('span')
    hint.className = 'snippet-hint'
    hint.textContent = 'Ctrl+Enter 发送 · Ctrl+Shift+Backspace 清空'
    this.clearBtn = document.createElement('button')
    this.clearBtn.type = 'button'
    this.clearBtn.className = 'dir-picker-btn'
    this.clearBtn.textContent = '清空'
    this.clearBtn.title = '清空全部内容与图片 (Ctrl+Shift+Backspace)'
    this.clearBtn.onclick = () => this.clear()
    this.saveBtn = document.createElement('button')
    this.saveBtn.type = 'button'
    this.saveBtn.className = 'dir-picker-btn'
    this.saveBtn.textContent = '存为指令'
    this.saveBtn.onclick = () => void this.saveAsSnippet()
    this.sendBtn = document.createElement('button')
    this.sendBtn.type = 'button'
    this.sendBtn.className = 'dir-picker-btn primary'
    this.sendBtn.textContent = '发送'
    this.sendBtn.onclick = () => void this.submit()
    const btns = document.createElement('div')
    btns.className = 'snippet-btns'
    btns.append(this.clearBtn, this.saveBtn, this.sendBtn)
    bar.append(hint, btns)

    this.box.append(this.input, this.attachmentsEl, bar)
    this.el.append(this.box)
    window.addEventListener('resize', () => this.position())
  }

  toggle(paneId: string) {
    this.open ? this.hide() : this.show(paneId)
  }

  bindDraft(id: string, key: string) {
    const prev = this.draftKeys.get(id)
    if (prev === key) return
    // The first conversation ID can arrive while the user is typing the next message.
    if (this.paneId === id && prev?.startsWith('pane:')) {
      this.draftKeys.set(id, key)
      if (this.flushDraft()) saveDraft(prev, null)
      return
    }
    if (this.paneId === id) this.hide()
    const current = this.drafts.get(id)
    this.draftKeys.set(id, key)
    if (prev?.startsWith('pane:') && current) {
      if (saveDraft(key, current)) saveDraft(prev, null)
      return
    }
    if (current) this.revokeAttachments(current.attachments)
    this.drafts.delete(id)
    const draft = loadDraft(key)
    if (!draft) return
    for (const a of draft.attachments) a.id = `att-${++this.attSeq}`
    this.drafts.set(id, draft)
  }

  draftKey(id: string): string {
    return this.draftKeys.get(id) ?? 'pane:' + id
  }

  hasDraft(id: string): boolean {
    if (this.paneId === id) return !!this.input.value || !!this.attachments.length
    return this.drafts.has(id)
  }

  flushDraft(): boolean {
    clearTimeout(this.draftTimer)
    if (!this.paneId) return true
    const id = this.paneId
    if (this.hasDraft(id)) this.drafts.set(id, { text: this.input.value, attachments: [...this.attachments] })
    else this.drafts.delete(id)
    return this.persist(id)
  }

  private persist(id: string): boolean {
    const ok = saveDraft(this.draftKey(id), this.drafts.get(id) ?? null)
    if (!ok) this.opts.toast('草稿保存失败，请在关闭前复制内容')
    return ok
  }

  show(paneId: string) {
    if (this.open) return
    this.paneId = paneId
    this.open = true
    const draft = this.drafts.get(paneId)
    this.input.value = draft?.text ?? ''
    this.attachments = draft ? [...draft.attachments] : []
    this.renderAttachments()
    this.el.classList.remove('hidden')
    this.position()
    this.opts.onOpen()
    this.input.focus()
    this.input.setSelectionRange(this.input.value.length, this.input.value.length)
  }

  /** Closes the box and keeps the current text and attachments as the pane's draft. */
  hide() {
    if (!this.open || this.sending) return
    this.flushDraft()
    this.attachments = []
    this.renderAttachments()
    this.close()
  }

  /** Clears the open composer's text, attachments, and stored draft for its pane. */
  clear() {
    if (!this.open || this.sending) return
    this.draftSeq++
    this.revokeAttachments(this.attachments)
    this.attachments = []
    this.renderAttachments()
    this.input.value = ''
    this.flushDraft()
    this.input.focus()
  }

  /** Keep the durable draft when detaching its live preview URLs. */
  paneClosed(paneId: string) {
    if (this.paneId === paneId) this.flushDraft()
    this.draftKeys.delete(paneId)
    if (this.activeSendPaneId === paneId) {
      this.sendSeq++
      this.activeSendPaneId = null
      this.setSendingState(false)
    }
    const saved = this.drafts.get(paneId)
    if (saved) {
      this.revokeAttachments(saved.attachments)
      this.drafts.delete(paneId)
    }
    if (this.open && this.paneId === paneId) {
      this.draftSeq++
      this.attachments = []
      this.renderAttachments()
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

  private revokeAttachments(list: ComposerAttachment[]) {
    for (const att of list) {
      if (att.previewUrl) URL.revokeObjectURL(att.previewUrl)
    }
  }

  private renderAttachments() {
    this.attachmentsEl.replaceChildren()
    if (this.attachments.length === 0) {
      this.attachmentsEl.classList.add('hidden')
      return
    }
    this.attachmentsEl.classList.remove('hidden')
    for (const att of this.attachments) {
      const chip = document.createElement('div')
      chip.className = 'composer-chip'
      chip.title = att.name

      const thumb = document.createElement('img')
      thumb.className = 'composer-thumb'
      if (att.previewUrl) thumb.src = att.previewUrl
      else thumb.classList.add('hidden')
      thumb.alt = att.name

      const label = document.createElement('span')
      label.className = 'composer-chip-name'
      label.textContent = att.name

      const remove = document.createElement('button')
      remove.type = 'button'
      remove.className = 'composer-chip-remove'
      remove.textContent = '×'
      remove.title = '移除图片'
      remove.disabled = this.sending
      remove.onclick = (e) => {
        e.stopPropagation()
        if (this.sending) return
        this.removeAttachment(att.id)
      }

      chip.append(thumb, label, remove)
      this.attachmentsEl.append(chip)
    }
  }

  private removeAttachment(id: string) {
    const idx = this.attachments.findIndex((a) => a.id === id)
    if (idx === -1) return
    const [removed] = this.attachments.splice(idx, 1)
    if (removed.previewUrl) URL.revokeObjectURL(removed.previewUrl)
    this.renderAttachments()
    this.flushDraft()
    if (this.open) this.input.focus()
  }

  private async attachPastedImage(mimeType: string, file: Blob) {
    const targetId = this.paneId
    if (!targetId || !this.open || this.sending) return
    if (file.size <= 0) return
    if (file.size > MAX_CLIPBOARD_IMAGE_BYTES) {
      this.opts.toast('图片超过 20 MB 上限，未粘贴')
      return
    }
    if (this.attachments.length + this.pendingPastes >= MAX_COMPOSER_ATTACHMENTS) {
      this.opts.toast(`单次最多附加 ${MAX_COMPOSER_ATTACHMENTS} 张图片`)
      return
    }

    const seq = this.draftSeq
    this.pendingPastes++
    let saved: { winPath: string; wslPath: string; size: number }
    try {
      const b64 = await blobToBase64(file)
      saved = await api.saveClipboardImage(mimeType, b64)
    } catch (err) {
      this.opts.toast(`粘贴图片失败：${err instanceof Error ? err.message : String(err)}`)
      return
    } finally {
      this.pendingPastes = Math.max(0, this.pendingPastes - 1)
    }

    if (!this.open || this.paneId !== targetId || this.sending || this.draftSeq !== seq) return
    if (this.attachments.length >= MAX_COMPOSER_ATTACHMENTS) {
      this.opts.toast(`单次最多附加 ${MAX_COMPOSER_ATTACHMENTS} 张图片`)
      return
    }

    const att: ComposerAttachment = {
      id: `att-${++this.attSeq}`,
      winPath: saved.winPath,
      wslPath: saved.wslPath,
      previewUrl: URL.createObjectURL(file),
      name: basenameOf(saved.winPath),
      size: saved.size,
    }
    this.attachments.push(att)
    this.renderAttachments()
    this.flushDraft()
  }

  private setSendingState(sending: boolean) {
    this.sending = sending
    this.input.readOnly = sending
    this.clearBtn.disabled = sending
    this.sendBtn.disabled = sending
    this.renderAttachments()
  }

  private async submit() {
    const id = this.paneId
    if (!id || this.sending) return
    if (this.pendingPastes > 0) {
      this.opts.toast('图片正在保存，请稍候')
      return
    }
    const text = this.input.value
    const attachments = [...this.attachments]
    if (!canSubmitDraft({ text, attachments })) return

    // Keep text and draft attachments until the send succeeds.
    const sendId = ++this.sendSeq
    this.activeSendPaneId = id
    this.setSendingState(true)
    let ok = false
    try {
      ok = await this.opts.send(id, text, attachments)
    } catch (err) {
      if (this.sendSeq !== sendId) return
      this.opts.toast(`发送失败：${err instanceof Error ? err.message : String(err)}`)
      if (this.open && this.paneId === id) {
        this.input.focus()
      } else {
        this.drafts.set(id, { text, attachments })
      }
      return
    } finally {
      if (this.sendSeq === sendId) {
        this.activeSendPaneId = null
        this.setSendingState(false)
      }
    }
    if (this.sendSeq !== sendId) return
    if (!ok) {
      this.opts.toast('格子已关闭')
      this.paneClosed(id)
      return
    }
    this.revokeAttachments(attachments)
    this.drafts.delete(id)
    clearTimeout(this.draftTimer)
    this.persist(id)
    if (this.open && this.paneId === id) {
      this.attachments = []
      this.renderAttachments()
      this.input.value = ''
      this.close()
    }
  }

  private async saveAsSnippet() {
    if (this.saving) return
    const text = this.input.value
    if (!text.trim()) {
      this.opts.toast(this.attachments.length > 0 ? '仅支持将文字内容存为指令' : '内容为空，没有保存')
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
