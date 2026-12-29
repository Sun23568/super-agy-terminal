import type { Action } from './keys'
import type { PaneView } from './pane-view'
import { elapsed, needsAttention, statusLabel } from './status'
import { terminalBadge } from './terminal-mode'

type TaskActions = {
  action: (action: Action) => void
  jump: (id: string) => void
  workspace: (anchor: HTMLElement) => void
}

export class TaskPanel {
  private bar = document.createElement('nav')
  private panel = document.createElement('aside')
  private search = document.createElement('input')
  private list = document.createElement('div')
  private toggleButton: HTMLButtonElement
  private pendingButton: HTMLButtonElement
  private zoomButton: HTMLButtonElement
  private balanceButton: HTMLButtonElement
  private undoButton: HTMLButtonElement
  private panes: PaneView[] = []
  private focused: string | null = null
  private rows = new Map<string, HTMLButtonElement>()
  open = false

  constructor(main: HTMLElement, private actions: TaskActions) {
    this.bar.className = 'task-toolbar'
    this.bar.setAttribute('aria-label', '终端工具栏')
    const button = (label: string, hint: string, action: Action | 'workspace') => {
      const btn = document.createElement('button')
      btn.textContent = label
      btn.title = hint
      btn.onclick = () => action === 'workspace' ? actions.workspace(btn) : actions.action(action)
      this.bar.append(btn)
      return btn
    }
    this.toggleButton = button('任务', '展开或收起任务列表 (Ctrl+Shift+B)', 'tasks')
    this.pendingButton = button('待处理', '跳到下一个待处理任务 (Ctrl+Shift+J)', 'nextPending')
    button('＋ 新建', '选择目录和终端 (Ctrl+Shift+O)', 'openDir')
    button('历史', '查看历史对话 (Ctrl+Shift+H)', 'history')
    this.undoButton = button('撤销关闭', '重新打开最近关闭的窗格 (Ctrl+Shift+T)', 'undoClose')
    this.balanceButton = button('均分', '按可用空间重新排列 (Ctrl+Shift+L)', 'balance')
    this.zoomButton = button('专注', '切换单窗格显示 (Ctrl+Shift+Enter)', 'zoom')
    button('工作区 ▾', '保存或恢复工作区', 'workspace')

    this.panel.className = 'task-panel hidden'
    this.panel.setAttribute('aria-label', '任务列表')
    this.search.type = 'search'
    this.search.placeholder = '搜索任务、目录或状态'
    this.search.setAttribute('aria-label', this.search.placeholder)
    this.search.oninput = () => this.renderList()
    this.search.onkeydown = e => {
      if (e.isComposing) return
      if (e.key === 'Enter') this.list.querySelector('button')?.click()
      if (e.key === 'Escape') {
        e.preventDefault()
        this.search.value = ''
        this.renderList()
        if (this.focused) actions.jump(this.focused)
      }
    }
    this.list.className = 'task-list'
    this.panel.append(this.search, this.list)
    document.body.append(this.bar, this.panel)
    main.setAttribute('aria-label', '终端窗格')
  }

  setOpen(open: boolean) {
    this.open = open
    this.toggleButton.setAttribute('aria-expanded', String(open))
    this.panel.classList.toggle('hidden', !open)
    document.body.classList.toggle('tasks-open', open)
    if (open) this.renderList()
  }

  jumpNext() {
    const pending = this.panes.filter(p => needsAttention(p.status.status))
    if (!pending.length) return
    const index = pending.findIndex(p => p.id === this.focused)
    this.actions.jump(pending[(index + 1) % pending.length].id)
  }

  sync(panes: PaneView[], focused: string | null, zoomed: boolean, undo: boolean) {
    this.panes = panes
    this.focused = focused
    const count = panes.filter(p => needsAttention(p.status.status)).length
    this.toggleButton.textContent = '任务 ' + panes.length
    this.pendingButton.textContent = '待处理 ' + count
    this.pendingButton.disabled = !count
    this.balanceButton.disabled = panes.length < 2
    this.zoomButton.textContent = zoomed ? '退出专注' : '专注'
    this.zoomButton.disabled = !panes.length
    this.undoButton.disabled = !undo
    if (this.open) this.renderList()
  }

  private renderList() {
    const query = this.search.value.trim().toLowerCase()
    const now = Date.now()
    const visible = this.panes.filter(p => {
      const { name, dir, terminal } = p.info
      return [name, dir, terminal, terminalBadge(terminal), statusLabel(p.status)].join(' ').toLowerCase().includes(query)
    })
    const priority = (p: PaneView) => needsAttention(p.status.status) ? 0 : p.status.unread ? 1 : 2
    visible.sort((a, b) => priority(a) - priority(b))
    const ids = new Set(visible.map(p => p.id))
    for (const [id, row] of this.rows) {
      if (ids.has(id)) continue
      row.remove()
      this.rows.delete(id)
    }
    if (!visible.length) {
      this.list.textContent = query ? '没有匹配的任务' : '暂无任务'
      return
    }
    if (!this.rows.size) this.list.replaceChildren()
    visible.forEach((p, i) => {
      let row = this.rows.get(p.id)
      if (!row) {
        row = document.createElement('button')
        row.className = 'task-row'
        row.innerHTML = '<span class="status-dot"></span><strong></strong><small></small><span class="task-dir"></span>'
        row.onclick = () => this.actions.jump(p.id)
        this.rows.set(p.id, row)
      }
      const { name, dir, terminal } = p.info
      const { status, unread } = p.status
      row.title = name + '\n' + dir
      row.setAttribute('aria-current', String(p.id === this.focused))
      row.children[0].className = 'status-dot ' + status + (unread ? ' unread' : '')
      const values = [name, [statusLabel(p.status), elapsed(p.status, now)].join(' ').trim(), terminalBadge(terminal) + ' · ' + dir]
      values.forEach((value, index) => {
        const field = row!.children[index + 1]
        if (field.textContent !== value) field.textContent = value
      })
      const at = this.list.children[i]
      if (at !== row) this.list.insertBefore(row, at ?? null)
    })
  }
}
