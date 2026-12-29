import { api, type UsageReport } from './api'
import { terminalModeLabel } from './terminal-mode'
import { trapTab } from './snippet-palette'
import { clampPercent, formatFetchedTime, formatResetLabel, formatWindowLabel, usageTone } from './usage-model'

function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err)
}

/** Ctrl+Shift+U / titlebar button: shows account quota usage from `agy usage --json`. */
export class UsageModal {
  readonly el: HTMLElement
  private dialog: HTMLElement
  private updatedEl: HTMLElement
  private refreshBtn: HTMLButtonElement
  private errorEl: HTMLElement
  private bodyEl: HTMLElement
  private cached: UsageReport | null = null
  private paneId?: string
  private title = document.createElement('span')
  private loading = false
  private reqSeq = 0
  open = false

  constructor(private onOpen: () => void, private onClose: () => void) {
    this.el = document.createElement('div')
    this.el.className = 'dir-picker-backdrop hidden'
    this.el.addEventListener('mousedown', (e) => {
      if (e.target === this.el) {
        e.preventDefault()
        this.hide()
      }
    })

    this.dialog = document.createElement('div')
    this.dialog.className = 'dir-picker usage-modal'
    this.dialog.tabIndex = -1
    this.dialog.setAttribute('role', 'dialog')
    this.dialog.setAttribute('aria-modal', 'true')
    this.dialog.setAttribute('aria-label', '账号用量')
    this.dialog.addEventListener('keydown', (e) => {
      if (e.key === 'Tab') {
        e.preventDefault()
        e.stopPropagation()
        trapTab(this.dialog, e.shiftKey)
      }
    })

    const head = document.createElement('div')
    head.className = 'dir-picker-head'

    const title = this.title
    title.className = 'dir-picker-title'
    title.textContent = '账号用量 (/usage)'

    this.updatedEl = document.createElement('span')
    this.updatedEl.className = 'usage-updated'

    this.refreshBtn = document.createElement('button')
    this.refreshBtn.type = 'button'
    this.refreshBtn.className = 'dir-picker-btn usage-refresh-btn'
    this.refreshBtn.textContent = '刷新'
    this.refreshBtn.onclick = () => void this.refresh()

    const closeBtn = document.createElement('button')
    closeBtn.type = 'button'
    closeBtn.className = 'dir-picker-close'
    closeBtn.textContent = '×'
    closeBtn.title = '关闭 (Esc)'
    closeBtn.onclick = () => this.hide()

    head.append(title, this.updatedEl, this.refreshBtn, closeBtn)

    const panel = document.createElement('div')
    panel.className = 'dir-picker-panel usage-panel'

    this.errorEl = document.createElement('div')
    this.errorEl.className = 'dir-picker-error hidden'

    this.bodyEl = document.createElement('div')
    this.bodyEl.className = 'usage-body'

    panel.append(this.errorEl, this.bodyEl)
    this.dialog.append(head, panel)
    this.el.append(this.dialog)
  }

  toggle(paneId?: string, terminal?: string) {
    this.open ? this.hide() : this.show(paneId, terminal)
  }

  show(paneId?: string, terminal?: string) {
    if (this.open) return
    if (this.paneId !== paneId) this.cached = null
    this.paneId = paneId
    this.title.textContent = paneId ? `${terminalModeLabel(terminal)} 账号用量` : '账号用量 (/usage)'
    this.open = true
    this.el.classList.remove('hidden')
    this.onOpen()
    this.setError('')
    this.renderBody()
    this.dialog.focus()
    void this.refresh()
  }

  hide() {
    if (!this.open) return
    this.open = false
    this.reqSeq++
    this.loading = false
    this.syncRefreshBtn()
    this.el.classList.add('hidden')
    this.onClose()
  }

  async refresh() {
    if (!this.open) return
    const seq = ++this.reqSeq
    this.loading = true
    this.setError('')
    this.syncRefreshBtn()
    if (!this.cached) this.renderBody()

    try {
      const report = await api.getUsage(this.paneId)
      if (!this.open || seq !== this.reqSeq) return
      this.cached = report
      this.loading = false
      this.syncRefreshBtn()
      this.renderBody()
    } catch (err) {
      if (!this.open || seq !== this.reqSeq) return
      this.loading = false
      this.syncRefreshBtn()
      this.setError(errorText(err))
      this.renderBody()
    }
  }

  private setError(msg: string) {
    this.errorEl.textContent = msg
    this.errorEl.classList.toggle('hidden', !msg)
  }

  private syncRefreshBtn() {
    this.refreshBtn.disabled = this.loading
    this.refreshBtn.textContent = this.loading ? '刷新中…' : '刷新'
  }

  private renderBody() {
    this.bodyEl.replaceChildren()
    if (this.cached?.fetchedAt) {
      const t = formatFetchedTime(this.cached.fetchedAt)
      this.updatedEl.textContent = t ? `更新于 ${t}` : ''
    } else {
      this.updatedEl.textContent = ''
    }

    if (!this.cached) {
      const empty = document.createElement('div')
      empty.className = 'dir-picker-empty'
      empty.textContent = this.loading ? '正在查询账号用量…' : '点击右上角「刷新」重新查询'
      this.bodyEl.append(empty)
      return
    }

    const report = this.cached
    if (report.groups.length > 0) {
      const nowMs = Date.now()
      for (const group of report.groups) {
        const card = document.createElement('section')
        card.className = 'usage-group'

        const nameEl = document.createElement('div')
        nameEl.className = 'usage-group-name'
        nameEl.textContent = group.name
        card.append(nameEl)

        if (group.description) {
          const descEl = document.createElement('div')
          descEl.className = 'usage-group-desc'
          descEl.textContent = group.description
          card.append(descEl)
        }

        const bucketsEl = document.createElement('div')
        bucketsEl.className = 'usage-buckets'
        for (const bucket of group.buckets) {
          const pct = clampPercent(bucket.remainingFraction)
          const tone = usageTone(pct)

          const row = document.createElement('div')
          row.className = 'usage-bucket'

          const top = document.createElement('div')
          top.className = 'usage-bucket-top'
          const label = document.createElement('span')
          label.className = 'usage-bucket-label'
          label.textContent = formatWindowLabel(bucket)
          const pctEl = document.createElement('span')
          pctEl.className = `usage-bucket-pct ${tone}`
          pctEl.textContent = `${pct}%`
          top.append(label, pctEl)

          const track = document.createElement('div')
          track.className = 'usage-track'
          const fill = document.createElement('div')
          fill.className = `usage-fill ${tone}`
          fill.style.width = `${pct}%`
          track.append(fill)

          const resetEl = document.createElement('div')
          resetEl.className = 'usage-bucket-reset'
          resetEl.textContent = formatResetLabel(bucket.resetTime, bucket.remainingFraction, nowMs)

          row.append(top, track, resetEl)
          bucketsEl.append(row)
        }

        card.append(bucketsEl)
        this.bodyEl.append(card)
      }
      return
    }

    if (report.rawText) {
      const pre = document.createElement('pre')
      pre.className = 'usage-raw'
      pre.textContent = report.rawText
      this.bodyEl.append(pre)
      return
    }

    const empty = document.createElement('div')
    empty.className = 'dir-picker-empty'
    empty.textContent = '暂无用量数据'
    this.bodyEl.append(empty)
  }
}
