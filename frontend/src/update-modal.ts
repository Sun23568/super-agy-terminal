import type { UpdateMeta, UpdateStatus } from './api'
import { trapTab } from './snippet-palette'
import {
  computePipeline,
  formatBuildTime,
  formatProgressText,
  formatVersionLabel,
  type UpdateFlowState,
} from './update-banner'

export interface UpdateModalDeps {
  onOpen: () => void
  onClose: () => void
  onCheck: () => Promise<void>
  onDownload: () => Promise<void>
  onApply: () => Promise<void>
  onSkip: (version: string) => Promise<void>
  onOpenReleases: (url: string) => Promise<void>
  onSaveProxy: (proxy: string) => Promise<void>
  loadMeta: () => Promise<UpdateMeta>
}

const PIPELINE_LABELS = ['检查清单', '验签下载', '重启切换'] as const

const KEYGEN_CMD = 'go run ./cmd/release-sign keygen --key-id k-20261222'
const RELEASE_CMD = './scripts/release.sh 0.1.0'

/**
 * Flat, rule-divided Update Center modal grounded in superTer's graphite/amber
 * terminal chrome. Keeps real signing readiness, release pipeline progress,
 * proxy settings, and copyable release commands in one place.
 */
export class UpdateModal {
  readonly el: HTMLElement
  private dialog: HTMLElement
  private currentVerEl: HTMLElement
  private buildMetaEl: HTMLElement
  private keyStateEl: HTMLElement
  private checkBtn: HTMLButtonElement

  private railFillEl: HTMLElement
  private stepEls: HTMLElement[] = []
  private headlineEl: HTMLElement
  private detailEl: HTMLElement
  private notesEl: HTMLElement
  private actionRowEl: HTMLElement

  private proxyInput: HTMLInputElement
  private proxySaveBtn: HTMLButtonElement
  private proxyFeedbackEl: HTMLElement

  private setupDetailsEl: HTMLDetailsElement

  private meta: UpdateMeta | null = null
  private flow: UpdateFlowState = { kind: 'idle' }
  open = false

  constructor(private deps: UpdateModalDeps) {
    this.el = document.createElement('div')
    this.el.className = 'upd-backdrop hidden'
    this.el.addEventListener('mousedown', (e) => {
      if (e.target === this.el) {
        e.preventDefault()
        this.hide()
      }
    })

    this.dialog = document.createElement('div')
    this.dialog.className = 'upd-modal'
    this.dialog.tabIndex = -1
    this.dialog.setAttribute('role', 'dialog')
    this.dialog.setAttribute('aria-modal', 'true')
    this.dialog.setAttribute('aria-label', '版本与更新')
    this.dialog.addEventListener('keydown', (e) => {
      if (e.key === 'Tab') {
        e.preventDefault()
        e.stopPropagation()
        trapTab(this.dialog, e.shiftKey)
      }
    })

    // Header
    const head = document.createElement('div')
    head.className = 'upd-head'
    const title = document.createElement('h2')
    title.className = 'upd-title'
    title.textContent = '版本与更新'
    const closeBtn = document.createElement('button')
    closeBtn.type = 'button'
    closeBtn.className = 'upd-icon-btn'
    closeBtn.textContent = '×'
    closeBtn.title = '关闭 (Esc)'
    closeBtn.setAttribute('aria-label', '关闭版本与更新窗口')
    closeBtn.onclick = () => this.hide()
    head.append(title, closeBtn)

    const body = document.createElement('div')
    body.className = 'upd-body'

    // Section 1: Current build & signing key readiness
    const verSec = document.createElement('section')
    verSec.className = 'upd-section upd-ver-row'
    const verLeft = document.createElement('div')
    verLeft.className = 'upd-ver-info'
    this.currentVerEl = document.createElement('div')
    this.currentVerEl.className = 'upd-ver-num'
    this.currentVerEl.textContent = 'dev'
    this.buildMetaEl = document.createElement('div')
    this.buildMetaEl.className = 'upd-meta-line'
    this.keyStateEl = document.createElement('div')
    this.keyStateEl.className = 'upd-key-state'
    verLeft.append(this.currentVerEl, this.buildMetaEl, this.keyStateEl)

    this.checkBtn = document.createElement('button')
    this.checkBtn.type = 'button'
    this.checkBtn.className = 'upd-btn'
    this.checkBtn.textContent = '检查更新'
    this.checkBtn.onclick = () => void this.deps.onCheck()
    verSec.append(verLeft, this.checkBtn)

    // Section 2: Release pipeline rail & status
    const pipeSec = document.createElement('section')
    pipeSec.className = 'upd-section'

    const railWrap = document.createElement('div')
    railWrap.className = 'upd-rail-wrap'
    const railTrack = document.createElement('div')
    railTrack.className = 'upd-rail-track'
    this.railFillEl = document.createElement('div')
    this.railFillEl.className = 'upd-rail-fill'
    railTrack.append(this.railFillEl)

    const stepsRow = document.createElement('div')
    stepsRow.className = 'upd-steps'
    for (const label of PIPELINE_LABELS) {
      const s = document.createElement('div')
      s.className = 'upd-step'
      const dot = document.createElement('span')
      dot.className = 'upd-step-dot'
      const txt = document.createElement('span')
      txt.className = 'upd-step-label'
      txt.textContent = label
      s.append(dot, txt)
      this.stepEls.push(s)
      stepsRow.append(s)
    }
    railWrap.append(railTrack, stepsRow)

    this.headlineEl = document.createElement('div')
    this.headlineEl.className = 'upd-headline'
    this.detailEl = document.createElement('p')
    this.detailEl.className = 'upd-detail'
    this.notesEl = document.createElement('div')
    this.notesEl.className = 'upd-notes hidden'
    this.actionRowEl = document.createElement('div')
    this.actionRowEl.className = 'upd-actions'

    pipeSec.append(railWrap, this.headlineEl, this.detailEl, this.notesEl, this.actionRowEl)

    // Section 3: Update proxy
    const proxySec = document.createElement('section')
    proxySec.className = 'upd-section'
    const proxyLabel = document.createElement('label')
    proxyLabel.className = 'upd-field-label'
    proxyLabel.textContent = '更新代理（可选）'
    const proxyRow = document.createElement('div')
    proxyRow.className = 'upd-proxy-row'
    this.proxyInput = document.createElement('input')
    this.proxyInput.type = 'text'
    this.proxyInput.className = 'upd-input'
    this.proxyInput.placeholder = 'http://127.0.0.1:7897（留空沿用系统环境变量）'
    this.proxyInput.spellcheck = false
    proxyLabel.htmlFor = 'upd-proxy-input'
    this.proxyInput.id = 'upd-proxy-input'
    this.proxyInput.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        e.preventDefault()
        void this.handleSaveProxy()
      }
    })
    this.proxySaveBtn = document.createElement('button')
    this.proxySaveBtn.type = 'button'
    this.proxySaveBtn.className = 'upd-btn'
    this.proxySaveBtn.textContent = '保存'
    this.proxySaveBtn.onclick = () => void this.handleSaveProxy()
    proxyRow.append(this.proxyInput, this.proxySaveBtn)

    this.proxyFeedbackEl = document.createElement('div')
    this.proxyFeedbackEl.className = 'upd-feedback hidden'
    proxySec.append(proxyLabel, proxyRow, this.proxyFeedbackEl)

    // Section 4: Collapsible release guide with copyable commands
    const guideSec = document.createElement('section')
    guideSec.className = 'upd-section upd-section-last'
    this.setupDetailsEl = document.createElement('details')
    this.setupDetailsEl.className = 'upd-guide'
    const summary = document.createElement('summary')
    summary.className = 'upd-guide-summary'
    summary.textContent = '自动发版配置命令'
    const guideBody = document.createElement('div')
    guideBody.className = 'upd-guide-body'

    const guideNote = document.createElement('p')
    guideNote.className = 'upd-detail'
    guideNote.textContent = '在本地生成 Ed25519 密钥对，将公钥与 Key ID 写入 GitHub Variables，私钥写入 Secret SUPERTER_UPDATE_PRIVATE_KEY，推送标签即可自动编译签名发版。'

    guideBody.append(
      guideNote,
      this.cmdRow('生成密钥', KEYGEN_CMD),
      this.cmdRow('发布标签', RELEASE_CMD),
    )
    this.setupDetailsEl.append(summary, guideBody)
    guideSec.append(this.setupDetailsEl)

    body.append(verSec, pipeSec, proxySec, guideSec)
    this.dialog.append(head, body)
    this.el.append(this.dialog)
    this.render()
  }

  show(flow: UpdateFlowState) {
    this.flow = flow
    if (!this.open) {
      this.open = true
      this.el.classList.remove('hidden')
      this.deps.onOpen()
      this.proxyFeedbackEl.classList.add('hidden')
      this.render()
      this.dialog.focus()
    } else {
      this.render()
    }
    void this.refreshMeta()
  }

  hide() {
    if (!this.open) return
    this.open = false
    this.el.classList.add('hidden')
    this.deps.onClose()
  }

  syncFlow(flow: UpdateFlowState) {
    this.flow = flow
    this.render()
  }

  async refreshMeta() {
    try {
      const m = await this.deps.loadMeta()
      this.meta = m
      if (document.activeElement !== this.proxyInput) {
        this.proxyInput.value = m.proxy
      }
      if (!m.keyConfigured) {
        this.setupDetailsEl.open = true
      }
      this.render()
    } catch {
      // Keep last known metadata; check action surfaces explicit error text.
    }
  }

  private async handleSaveProxy() {
    const val = this.proxyInput.value.trim()
    this.proxySaveBtn.disabled = true
    this.proxyFeedbackEl.classList.add('hidden')
    try {
      await this.deps.onSaveProxy(val)
      if (this.meta) this.meta.proxy = val
      this.proxyFeedbackEl.dataset.tone = 'ok'
      this.proxyFeedbackEl.textContent = val ? `已保存代理：${val}` : '已清空代理，沿用系统环境变量'
      this.proxyFeedbackEl.classList.remove('hidden')
    } catch (err) {
      this.proxyFeedbackEl.dataset.tone = 'err'
      this.proxyFeedbackEl.textContent = err instanceof Error ? err.message : String(err)
      this.proxyFeedbackEl.classList.remove('hidden')
    } finally {
      this.proxySaveBtn.disabled = false
    }
  }

  private cmdRow(label: string, cmd: string): HTMLElement {
    const row = document.createElement('div')
    row.className = 'upd-cmd-row'
    const lbl = document.createElement('span')
    lbl.className = 'upd-cmd-label'
    lbl.textContent = label
    const code = document.createElement('code')
    code.className = 'upd-cmd-code'
    code.textContent = cmd
    const copyBtn = document.createElement('button')
    copyBtn.type = 'button'
    copyBtn.className = 'upd-btn upd-btn-sm'
    copyBtn.textContent = '复制'
    copyBtn.onclick = () => {
      void navigator.clipboard.writeText(cmd).then(() => {
        copyBtn.textContent = '已复制'
        setTimeout(() => {
          copyBtn.textContent = '复制'
        }, 1600)
      }).catch(() => {
        copyBtn.textContent = '复制失败'
      })
    }
    row.append(lbl, code, copyBtn)
    return row
  }

  private btn(label: string, variant: string, onClick: () => void, disabled = false): HTMLButtonElement {
    const b = document.createElement('button')
    b.type = 'button'
    b.className = variant ? `upd-btn ${variant}` : 'upd-btn'
    b.textContent = label
    b.disabled = disabled
    b.onclick = onClick
    return b
  }

  private renderMeta() {
    const ver = this.meta?.version ?? 'dev'
    this.currentVerEl.textContent = `当前版本 ${formatVersionLabel(ver)}`
    const parts: string[] = []
    if (this.meta?.commit) parts.push(`提交 ${this.meta.commit}`)
    const bt = this.meta?.buildTime ? formatBuildTime(this.meta.buildTime) : ''
    if (bt) parts.push(`构建于 ${bt}`)
    this.buildMetaEl.textContent = parts.length > 0 ? parts.join('，') : '本地开发构建'
    this.buildMetaEl.classList.toggle('hidden', parts.length === 0 && ver !== 'dev')

    if (!this.meta) {
      this.keyStateEl.textContent = '正在读取签名配置…'
      this.keyStateEl.dataset.tone = 'muted'
      return
    }
    if (this.meta.keyConfigured) {
      this.keyStateEl.textContent = `已配置 Ed25519 验签公钥（${this.meta.keyIds.join(', ')}）`
      this.keyStateEl.dataset.tone = 'ok'
    } else {
      this.keyStateEl.textContent = '尚未配置更新验签公钥，当前构建处于离线安全模式'
      this.keyStateEl.dataset.tone = 'signal'
    }
  }

  private render() {
    this.renderMeta()
    const snap = computePipeline(this.flow)
    this.railFillEl.style.width = `${snap.fillPercent}%`
    this.railFillEl.dataset.tone = this.flow.kind === 'ready' ? 'ok' : this.flow.kind === 'error' ? 'err' : 'signal'
    this.stepEls.forEach((el, i) => {
      el.dataset.state = snap.steps[i]
    })

    this.checkBtn.disabled = this.flow.kind === 'checking' || this.flow.kind === 'downloading'
    this.checkBtn.textContent = this.flow.kind === 'checking' ? '检查中…' : '检查更新'
    this.notesEl.classList.add('hidden')
    this.notesEl.textContent = ''
    this.actionRowEl.replaceChildren()

    const releasesUrl = this.meta?.releasesUrl ?? 'https://github.com/Sun23568/super-agy-terminal/releases'
    const showNotes = (st: UpdateStatus) => {
      if (st.notes?.trim()) {
        this.notesEl.textContent = st.notes.trim()
        this.notesEl.classList.remove('hidden')
      }
    }

    switch (this.flow.kind) {
      case 'idle':
        if (this.meta && !this.meta.keyConfigured) {
          this.headlineEl.textContent = '等待配置发版签名密钥'
          this.detailEl.textContent = '展开下方「自动发版配置命令」生成密钥对并写入 GitHub 仓库变量后，打标签即可触发自动发版与端内验签更新。'
          this.actionRowEl.append(this.btn('打开下载页', '', () => void this.deps.onOpenReleases(releasesUrl)))
        } else {
          this.headlineEl.textContent = '随时检查最新版本'
          this.detailEl.textContent = '启动 4 秒后检查，随后每 5 分钟在后台静默复查；发现签名新版时在右下角提示，保持终端窗口不受打断。'
          this.actionRowEl.append(this.btn('打开下载页', '', () => void this.deps.onOpenReleases(releasesUrl)))
        }
        break
      case 'checking':
        this.headlineEl.textContent = '正在获取签名清单'
        this.detailEl.textContent = '从 GitHub Releases 读取 manifest.json 与签名文件并执行 Ed25519 校验。'
        break
      case 'uptodate': {
        const relUrl = this.flow.status.releaseUrl
        this.headlineEl.textContent = `已是最新版本（${formatVersionLabel(this.flow.status.currentVersion)}）`
        this.detailEl.textContent = this.flow.status.latestVersion
          ? `远端最新签名版本为 ${formatVersionLabel(this.flow.status.latestVersion)}，无需更新。`
          : '远端校验通过。'
        this.actionRowEl.append(this.btn('打开下载页', '', () => void this.deps.onOpenReleases(relUrl)))
        break
      }
      case 'available': {
        const st = this.flow.status
        this.headlineEl.textContent = `发现新版本 ${formatVersionLabel(st.latestVersion)}`
        this.detailEl.textContent = '清单已通过 Ed25519 验签。点击下载将在同目录校验 SHA-256 与 PE 文件头，运行中的格子保持不受影响。'
        showNotes(st)
        this.actionRowEl.append(
          this.btn('下载并校验', 'primary', () => void this.deps.onDownload()),
          st.skipped
            ? this.btn('恢复提醒', '', () => void this.deps.onSkip(''))
            : this.btn(`跳过 ${formatVersionLabel(st.latestVersion)}`, '', () => void this.deps.onSkip(st.latestVersion)),
          this.btn('打开下载页', '', () => void this.deps.onOpenReleases(st.releaseUrl)),
        )
        break
      }
      case 'downloading': {
        const st = this.flow.status
        this.headlineEl.textContent = `正在下载校验 ${formatVersionLabel(st.latestVersion)}`
        this.detailEl.textContent = `进度：${formatProgressText(this.flow.downloaded, this.flow.total)}`
        showNotes(st)
        break
      }
      case 'ready': {
        const st = this.flow.status
        this.headlineEl.textContent = `${formatVersionLabel(st.latestVersion)} 已就绪`
        this.detailEl.textContent = '更新包已写入同目录并完成完整性校验。重启切换时当前窗口会关闭并保持空白布局，原有对话可在历史面板恢复；启动失败会自动回滚旧版。'
        showNotes(st)
        this.actionRowEl.append(
          this.btn('重启并更新', 'ok', () => void this.deps.onApply()),
          this.btn('稍后', '', () => this.hide()),
        )
        break
      }
      case 'error': {
        const errUrl = this.flow.releaseUrl || releasesUrl
        this.headlineEl.textContent = '更新未完成'
        this.detailEl.textContent = this.flow.message
        if (this.flow.canRetryDownload && !this.flow.readOnlyDir) {
          this.actionRowEl.append(this.btn('重试下载', 'primary', () => void this.deps.onDownload()))
        }
        this.actionRowEl.append(
          this.btn('重新检查', '', () => void this.deps.onCheck()),
          this.btn('打开下载页', this.flow.readOnlyDir ? 'primary' : '', () => void this.deps.onOpenReleases(errUrl)),
        )
        break
      }
    }
  }
}
