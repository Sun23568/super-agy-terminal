import type { PaneView } from './pane-view'
import { elapsed, needsAttention, statusLabel } from './status'
import { terminalBadge } from './terminal-mode'

type TaskActions = {
  jump: (id: string) => void
  close: () => void
}

export class TaskPanel {
  private panel = document.createElement('aside')
  private search = document.createElement('input')
  private list = document.createElement('div')
  private panes: PaneView[] = []
  private focused: string | null = null
  private rows = new Map<string, HTMLButtonElement>()
  open = false

  constructor(main: HTMLElement, private actions: TaskActions) {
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
    const close = document.createElement('button')
    close.textContent = '×'
    close.title = '收起任务列表 (Ctrl+Shift+B)'
    close.setAttribute('aria-label', '收起任务列表')
    close.onclick = actions.close
    const header = document.createElement('div')
    header.className = 'task-search'
    header.append(this.search, close)
    this.list.className = 'task-list'
    this.panel.append(header, this.list)
    document.body.append(this.panel)
    main.setAttribute('aria-label', '终端窗格')
  }

  setOpen(open: boolean) {
    this.open = open
    this.panel.classList.toggle('hidden', !open)
    document.body.classList.toggle('tasks-open', open)
    if (open) this.renderList()
  }

  get pending() {
    return this.panes.filter(p => needsAttention(p.status.status))
  }

  jumpNext() {
    const pending = this.pending
    if (!pending.length) return
    const index = pending.findIndex(p => p.id === this.focused)
    this.actions.jump(pending[(index + 1) % pending.length].id)
  }

  sync(panes: PaneView[], focused: string | null) {
    this.panes = panes
    this.focused = focused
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
