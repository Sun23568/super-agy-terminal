import type { UpdateProgress, UpdateStatus } from './api'

export type UpdateFlowState =
  | { kind: 'idle' }
  | { kind: 'checking' }
  | { kind: 'uptodate'; status: UpdateStatus }
  | { kind: 'available'; status: UpdateStatus }
  | { kind: 'downloading'; status: UpdateStatus; downloaded: number; total: number }
  | { kind: 'ready'; status: UpdateStatus }
  | { kind: 'error'; message: string; releaseUrl: string; readOnlyDir?: boolean; canRetryDownload?: boolean }

export type PipelineStepState = 'pending' | 'active' | 'done' | 'error'

export type PipelineSnapshot = {
  steps: [PipelineStepState, PipelineStepState, PipelineStepState]
  fillPercent: number
}

export function computePipeline(state: UpdateFlowState): PipelineSnapshot {
  switch (state.kind) {
    case 'idle':
      return { steps: ['pending', 'pending', 'pending'], fillPercent: 0 }
    case 'checking':
      return { steps: ['active', 'pending', 'pending'], fillPercent: 12 }
    case 'uptodate':
      return { steps: ['done', 'pending', 'pending'], fillPercent: 0 }
    case 'available':
      return { steps: ['done', 'pending', 'pending'], fillPercent: 50 }
    case 'downloading': {
      const ratio = state.total > 0 ? Math.min(1, state.downloaded / state.total) : 0.15
      return { steps: ['done', 'active', 'pending'], fillPercent: 50 + Math.round(ratio * 50) }
    }
    case 'ready':
      return { steps: ['done', 'done', 'active'], fillPercent: 100 }
    case 'error':
      return { steps: ['error', 'pending', 'pending'], fillPercent: 0 }
  }
}

export function formatProgressText(downloaded: number, total: number): string {
  const mb = (n: number) => `${(n / (1024 * 1024)).toFixed(1)} MB`
  if (total > 0) {
    const pct = Math.min(100, Math.floor((downloaded * 100) / total))
    return `${pct}%（${mb(downloaded)} / ${mb(total)}）`
  }
  return mb(downloaded)
}

export function formatProgressPercent(downloaded: number, total: number): number {
  if (total <= 0) return 0
  return Math.min(100, Math.max(0, Math.floor((downloaded * 100) / total)))
}

export function formatVersionLabel(ver: string): string {
  const v = ver.trim()
  if (!v || v === 'dev') return 'dev'
  return v.startsWith('v') || v.startsWith('V') ? v : `v${v}`
}

export function formatBuildTime(raw: string): string {
  const s = raw.trim()
  if (!s) return ''
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return s
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export interface UpdateBannerDeps {
  onOpenCenter: () => void
  onDownload: () => Promise<void>
  onApply: () => Promise<void>
}

/**
 * Quiet bottom-right dock strip that surfaces update states without covering
 * top pane titlebars or stealing focus from active terminal sessions.
 */
export class UpdateBanner {
  readonly el: HTMLElement
  private textEl: HTMLElement
  private actionsEl: HTMLElement
  private railFill: HTMLElement
  private closeBtn: HTMLButtonElement
  private visible = false

  constructor(private deps: UpdateBannerDeps) {
    this.el = document.createElement('div')
    this.el.className = 'upd-dock hidden'
    this.el.setAttribute('role', 'status')
    this.el.setAttribute('aria-live', 'polite')

    const row = document.createElement('div')
    row.className = 'upd-dock-row'

    this.textEl = document.createElement('span')
    this.textEl.className = 'upd-dock-text'

    this.actionsEl = document.createElement('div')
    this.actionsEl.className = 'upd-dock-actions'

    this.closeBtn = document.createElement('button')
    this.closeBtn.type = 'button'
    this.closeBtn.className = 'upd-icon-btn'
    this.closeBtn.textContent = '×'
    this.closeBtn.title = '收起提示'
    this.closeBtn.setAttribute('aria-label', '收起更新提示')
    this.closeBtn.onclick = () => this.hide()

    row.append(this.textEl, this.actionsEl, this.closeBtn)

    const rail = document.createElement('div')
    rail.className = 'upd-dock-rail'
    this.railFill = document.createElement('div')
    this.railFill.className = 'upd-dock-rail-fill'
    rail.append(this.railFill)

    this.el.append(row, rail)
  }

  hide() {
    this.visible = false
    this.el.classList.add('hidden')
  }

  sync(state: UpdateFlowState, modalOpen: boolean) {
    if (modalOpen || state.kind === 'idle' || state.kind === 'uptodate' || state.kind === 'checking') {
      this.el.classList.add('hidden')
      return
    }
    this.visible = true
    this.el.dataset.tone = state.kind === 'ready' ? 'ok' : state.kind === 'error' ? 'err' : 'signal'
    this.actionsEl.replaceChildren()
    this.railFill.style.width = '0%'

    switch (state.kind) {
      case 'available':
        this.textEl.textContent = `新版 ${formatVersionLabel(state.status.latestVersion)} 可用`
        this.actionsEl.append(
          this.btn('详情', '', () => this.deps.onOpenCenter()),
          this.btn('下载', 'primary', () => void this.deps.onDownload()),
        )
        break
      case 'downloading': {
        const pct = formatProgressPercent(state.downloaded, state.total)
        this.textEl.textContent = `下载校验 ${formatVersionLabel(state.status.latestVersion)}${state.total > 0 ? `（${pct}%）` : '…'}`
        this.railFill.style.width = `${state.total > 0 ? pct : 15}%`
        this.actionsEl.append(this.btn('详情', '', () => this.deps.onOpenCenter()))
        break
      }
      case 'ready':
        this.textEl.textContent = `${formatVersionLabel(state.status.latestVersion)} 已就绪`
        this.railFill.style.width = '100%'
        this.actionsEl.append(
          this.btn('详情', '', () => this.deps.onOpenCenter()),
          this.btn('重启更新', 'ok', () => void this.deps.onApply()),
        )
        break
      case 'error':
        this.textEl.textContent = state.message
        this.actionsEl.append(this.btn('查看详情', '', () => this.deps.onOpenCenter()))
        break
    }
    if (this.visible) this.el.classList.remove('hidden')
  }

  private btn(label: string, variant: string, onClick: () => void): HTMLButtonElement {
    const b = document.createElement('button')
    b.type = 'button'
    b.className = variant ? `upd-dock-btn ${variant}` : 'upd-dock-btn'
    b.textContent = label
    b.onclick = onClick
    return b
  }
}

export type { UpdateProgress }
