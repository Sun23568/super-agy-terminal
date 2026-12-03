import { api, type HistoryRecord } from './api'
import {
  groupHistoryByDir,
  isGroupCollapsed,
  loadCollapsedKeys,
  saveCollapsedKeys,
  toggleCollapsedKey,
  type HistoryGroup,
} from './history-groups'

function fmt(ts: string) {
  const d = new Date(ts)
  if (isNaN(d.getTime()) || d.getFullYear() < 2000) return ''
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

export class HistoryPanel {
  readonly el: HTMLElement
  private input: HTMLInputElement
  private list: HTMLElement
  private timer = 0
  private reqSeq = 0
  private lastRecords: HistoryRecord[] = []
  private collapsed = loadCollapsedKeys()
  private searchCollapsed = new Set<string>()
  open = false

  constructor(private onPick: (rec: HistoryRecord) => void, private onClose: () => void) {
    this.el = document.createElement('aside')
    this.el.className = 'history hidden'
    const head = document.createElement('div')
    head.className = 'history-head'
    const title = document.createElement('span')
    title.textContent = '历史窗口'
    const closeBtn = document.createElement('button')
    closeBtn.textContent = '×'
    closeBtn.title = '收起 (Esc)'
    closeBtn.onclick = () => this.hide()
    head.append(title, closeBtn)
    this.input = document.createElement('input')
    this.input.placeholder = '按名字搜索…'
    this.input.addEventListener('input', () => {
      this.searchCollapsed.clear()
      clearTimeout(this.timer)
      this.timer = window.setTimeout(() => this.refresh(), 150)
    })
    this.input.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') this.hide()
      if (e.key === 'Enter') {
        ;(this.list.querySelector('.history-group:not(.collapsed) .history-item') as HTMLElement | null)?.click()
      }
    })
    this.list = document.createElement('div')
    this.list.className = 'history-list'
    this.el.append(head, this.input, this.list)
  }

  toggle() {
    this.open ? this.hide() : this.show()
  }

  show() {
    this.open = true
    this.el.classList.remove('hidden')
    this.input.value = ''
    this.searchCollapsed.clear()
    this.refresh()
    this.input.focus()
  }

  hide() {
    if (!this.open) return
    this.open = false
    this.el.classList.add('hidden')
    this.onClose()
  }

  async refresh() {
    const seq = ++this.reqSeq
    const recs = (await api.listHistory(this.input.value)) || []
    if (seq !== this.reqSeq) return
    this.lastRecords = recs
    this.renderList()
  }

  private renderList() {
    this.list.replaceChildren()
    const isSearching = this.input.value.trim().length > 0
    if (this.lastRecords.length === 0) {
      const empty = document.createElement('div')
      empty.className = 'history-empty'
      empty.textContent = isSearching ? '没有匹配的窗口' : '还没有关闭过的窗口'
      this.list.append(empty)
      return
    }
    const groups = groupHistoryByDir(this.lastRecords)
    for (const g of groups) {
      this.list.append(this.group(g, isSearching))
    }
  }

  private group(g: HistoryGroup, isSearching: boolean) {
    const collapsed = isGroupCollapsed(g.key, this.collapsed, isSearching, this.searchCollapsed)
    const section = document.createElement('section')
    section.className = collapsed ? 'history-group collapsed' : 'history-group'

    const head = document.createElement('button')
    head.type = 'button'
    head.className = 'history-group-head'
    head.setAttribute('aria-expanded', String(!collapsed))
    head.onclick = () => {
      if (isSearching) {
        this.searchCollapsed = toggleCollapsedKey(this.searchCollapsed, g.key)
      } else {
        this.collapsed = toggleCollapsedKey(this.collapsed, g.key)
        saveCollapsedKeys(this.collapsed)
      }
      this.renderList()
    }

    const top = document.createElement('div')
    top.className = 'history-group-top'
    const arrow = document.createElement('span')
    arrow.className = 'history-group-arrow'
    arrow.textContent = collapsed ? '▸' : '▾'
    const name = document.createElement('span')
    name.className = 'history-group-name'
    name.textContent = g.label
    const count = document.createElement('span')
    count.className = 'history-group-count'
    count.textContent = String(g.records.length)
    top.append(arrow, name, count)
    head.append(top)

    if (g.fullPath) {
      const path = document.createElement('div')
      path.className = 'history-group-path'
      path.textContent = g.fullPath
      path.title = g.fullPath
      head.append(path)
    }

    const items = document.createElement('div')
    items.className = 'history-group-items'
    if (!collapsed) {
      for (const r of g.records) items.append(this.item(r))
    }

    section.append(head, items)
    return section
  }

  private item(r: HistoryRecord) {
    const row = document.createElement('div')
    row.className = 'history-item'
    const bar = document.createElement('div')
    bar.className = 'history-bar'
    bar.style.background = r.color
    const name = document.createElement('span')
    name.textContent = r.name
    const del = document.createElement('button')
    del.className = 'history-del'
    del.textContent = '删除'
    del.onclick = async (e) => {
      e.stopPropagation()
      if (!window.confirm(`删除历史记录「${r.name}」？`)) return
      await api.deleteHistory(r.key)
      this.refresh()
    }
    bar.append(name, del)
    const meta = document.createElement('div')
    meta.className = 'history-meta'
    const parts = [fmt(r.closedAt)].filter(Boolean)
    if (!r.convId) parts.push('无对话')
    meta.textContent = parts.join(' · ')
    row.append(bar, meta)
    row.onclick = () => {
      this.onPick(r)
      this.hide()
    }
    return row
  }
}
