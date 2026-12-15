import { api, type HistoryRecord } from './api'
import {
  getRemainingRecordCount,
  getVisibleRecordCount,
  groupHistoryByDir,
  isGroupCollapsed,
  loadMoreRecordCount,
  toggleGroupKey,
  type HistoryGroup,
} from './history-groups'

export class HistoryPanel {
  readonly el: HTMLElement
  private input: HTMLInputElement
  private list: HTMLElement
  private timer = 0
  private reqSeq = 0
  private lastRecords: HistoryRecord[] = []
  private expanded = new Set<string>()
  private searchCollapsed = new Set<string>()
  private loadedCounts = new Map<string, number>()
  private searchLoadedCounts = new Map<string, number>()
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
      this.searchLoadedCounts.clear()
      this.list.scrollTop = 0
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
    this.expanded.clear()
    this.searchCollapsed.clear()
    this.loadedCounts.clear()
    this.searchLoadedCounts.clear()
    this.list.scrollTop = 0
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
    const prevScrollTop = this.list.scrollTop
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
    this.list.scrollTop = prevScrollTop
  }

  private group(g: HistoryGroup, isSearching: boolean) {
    const collapsed = isGroupCollapsed(g.key, this.expanded, isSearching, this.searchCollapsed)
    const section = document.createElement('section')
    section.className = collapsed ? 'history-group collapsed' : 'history-group'

    const head = document.createElement('button')
    head.type = 'button'
    head.className = 'history-group-head'
    head.setAttribute('aria-expanded', String(!collapsed))
    head.onclick = () => {
      if (isSearching) {
        this.searchCollapsed = toggleGroupKey(this.searchCollapsed, g.key)
        if (this.searchCollapsed.has(g.key)) this.searchLoadedCounts.delete(g.key)
      } else {
        this.expanded = toggleGroupKey(this.expanded, g.key)
        if (!this.expanded.has(g.key)) this.loadedCounts.delete(g.key)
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
      const counts = isSearching ? this.searchLoadedCounts : this.loadedCounts
      const visibleCount = getVisibleRecordCount(g.records.length, counts.get(g.key))
      for (const r of g.records.slice(0, visibleCount)) items.append(this.item(r))
      const remaining = getRemainingRecordCount(g.records.length, counts.get(g.key))
      if (remaining > 0) {
        const moreBtn = document.createElement('button')
        moreBtn.type = 'button'
        moreBtn.className = 'history-more'
        moreBtn.textContent = `加载更多（剩余 ${remaining} 条）`
        moreBtn.onclick = () => {
          counts.set(g.key, loadMoreRecordCount(g.records.length, counts.get(g.key)))
          this.renderList()
        }
        items.append(moreBtn)
      }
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
    row.append(bar)
    if (!r.convId) {
      const meta = document.createElement('div')
      meta.className = 'history-meta'
      meta.textContent = '无对话'
      row.append(meta)
    }
    row.onclick = () => {
      this.onPick(r)
      this.hide()
    }
    return row
  }
}
