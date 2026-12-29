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
import { normalizeTerminalMode, terminalBadge, terminalModeLabel } from './terminal-mode'
import { readLocal, saveDraft, saveLocal, sessionKey } from './workspace'

function recentTime(record: HistoryRecord): string {
  const time = Date.parse(record.closedAt) || Date.parse(record.createdAt)
  if (!Number.isFinite(time) || time <= 0) return ''
  const minutes = Math.max(0, Math.floor((Date.now() - time) / 60000))
  if (minutes < 1) return '刚刚'
  if (minutes < 60) return minutes + ' 分钟前'
  if (minutes < 1440) return Math.floor(minutes / 60) + ' 小时前'
  return new Date(time).toLocaleDateString('zh-CN')
}

function formatError(err: unknown): string {
  if (err instanceof Error) return err.message
  return String(err)
}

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
  private deleting = false
  private favorites = new Set<string>()
  private onlyFavorites = false
  open = false

  constructor(
    private onPick: (rec: HistoryRecord) => void,
    private onClose: () => void,
    private onError?: (msg: string) => void,
    private isOpen: (r: HistoryRecord) => boolean = () => false,
  ) {
    const stored = readLocal('favorites')
    if (Array.isArray(stored)) this.favorites = new Set(stored.filter(k => typeof k === 'string'))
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
    const favorites = document.createElement('button')
    favorites.className = 'history-filter'
    favorites.textContent = '★ 只看收藏'
    favorites.setAttribute('aria-pressed', 'false')
    favorites.onclick = () => {
      this.onlyFavorites = !this.onlyFavorites
      favorites.setAttribute('aria-pressed', String(this.onlyFavorites))
      this.searchCollapsed.clear()
      this.list.scrollTop = 0
      this.renderList()
    }
    head.append(title, favorites, closeBtn)
    this.input = document.createElement('input')
    this.input.placeholder = '搜索名称或目录…'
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
    try {
      const recs = (await api.listHistory(this.input.value)) || []
      if (seq !== this.reqSeq) return
      this.lastRecords = recs
      this.renderList()
    } catch (err) {
      if (seq === this.reqSeq) this.onError?.('读取历史失败：' + formatError(err))
    }
  }

  private renderList() {
    const prevScrollTop = this.list.scrollTop
    this.list.replaceChildren()
    const isSearching = this.onlyFavorites || this.input.value.trim().length > 0
    const records = this.onlyFavorites ? this.lastRecords.filter(r => this.favorites.has(r.key)) : this.lastRecords
    if (records.length === 0) {
      const empty = document.createElement('div')
      empty.className = 'history-empty'
      empty.textContent = this.onlyFavorites ? '没有匹配的收藏' : isSearching ? '没有匹配的窗口' : '还没有历史对话'
      this.list.append(empty)
      return
    }
    const groups = groupHistoryByDir(records)
    for (const g of groups) {
      g.records.sort((a, b) => Number(this.favorites.has(b.key)) - Number(this.favorites.has(a.key)))
      this.list.append(this.group(g, isSearching))
    }
    this.list.scrollTop = prevScrollTop
  }

  private group(g: HistoryGroup, isSearching: boolean) {
    const collapsed = isGroupCollapsed(g.key, this.expanded, isSearching, this.searchCollapsed)
    const section = document.createElement('section')
    section.className = collapsed ? 'history-group collapsed' : 'history-group'

    const header = document.createElement('div')
    header.className = 'history-group-header'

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

    const delBtn = document.createElement('button')
    delBtn.type = 'button'
    delBtn.className = 'history-group-del'
    delBtn.textContent = '删除'
    delBtn.title = isSearching ? '删除该目录下当前匹配的对话' : '删除该目录的全部历史对话'
    delBtn.setAttribute('aria-label', `删除目录 ${g.label}`)
    delBtn.onclick = (e) => {
      e.stopPropagation()
      void this.deleteGroup(g, isSearching)
    }

    header.append(head, delBtn)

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

    section.append(header, items)
    return section
  }

  private async deleteGroup(g: HistoryGroup, isSearching: boolean) {
    if (this.deleting) return
    const confirmMsg = isSearching
      ? `删除目录「${g.label}」下当前匹配的 ${g.records.length} 条历史对话？`
      : g.fullPath
        ? `删除目录「${g.label}」下的全部 ${g.records.length} 条历史对话？\n${g.fullPath}`
        : `删除「${g.label}」下的全部 ${g.records.length} 条历史对话？`
    if (!window.confirm(confirmMsg)) return

    this.deleting = true
    try {
      if (isSearching) {
        await api.deleteHistoryBatch(g.records.map((r) => r.key))
        this.searchCollapsed.delete(g.key)
        this.searchLoadedCounts.delete(g.key)
      } else {
        await api.deleteHistoryDir(g.fullPath)
        this.expanded.delete(g.key)
        this.loadedCounts.delete(g.key)
      }
      this.forget(g.records)
      await this.refresh()
    } catch (err) {
      this.onError?.(`删除失败：${formatError(err)}`)
    } finally {
      this.deleting = false
    }
  }

  private async deleteItem(r: HistoryRecord) {
    if (this.deleting) return
    if (!window.confirm(`删除历史对话「${r.name}」？`)) return

    this.deleting = true
    try {
      await api.deleteHistory(r.key)
      this.forget([r])
      await this.refresh()
    } catch (err) {
      this.onError?.(`删除失败：${formatError(err)}`)
    } finally {
      this.deleting = false
    }
  }

  private forget(records: HistoryRecord[]) {
    for (const r of records) {
      this.favorites.delete(r.key)
      if (r.convId && !this.isOpen(r)) saveDraft(sessionKey({ ...r, id: r.paneId }), null)
    }
    saveLocal('favorites', [...this.favorites])
  }

  private item(r: HistoryRecord) {
    const row = document.createElement('div')
    row.className = 'history-item'
    const bar = document.createElement('div')
    bar.className = 'history-bar'
    bar.style.background = r.color
    const termMode = normalizeTerminalMode(r.terminal)
    const badge = document.createElement('span')
    badge.className = `history-term ${termMode}`
    badge.textContent = terminalBadge(termMode)
    badge.title = `${terminalModeLabel(termMode)} 会话`
    const name = document.createElement('span')
    name.className = 'history-name'
    name.textContent = r.name
    name.title = r.name
    const del = document.createElement('button')
    del.type = 'button'
    del.className = 'history-del'
    del.textContent = '删除'
    del.title = '删除该历史对话'
    del.setAttribute('aria-label', `删除对话 ${r.name}`)
    del.onclick = (e) => {
      e.stopPropagation()
      void this.deleteItem(r)
    }
    const star = document.createElement('button')
    star.className = 'history-star'
    star.textContent = this.favorites.has(r.key) ? '★' : '☆'
    star.title = this.favorites.has(r.key) ? '取消收藏' : '收藏对话'
    star.setAttribute('aria-label', star.title)
    star.onclick = (event) => {
      event.stopPropagation()
      const next = toggleGroupKey(this.favorites, r.key)
      if (!saveLocal('favorites', [...next])) {
        this.onError?.('收藏保存失败')
        return
      }
      this.favorites = next
      this.renderList()
    }
    bar.append(star, badge, name, del)
    row.append(bar)
    const meta = document.createElement('div')
    meta.className = 'history-meta'
    meta.textContent = [this.isOpen(r) ? '已打开' : '', recentTime(r), r.convId ? '' : '无对话'].filter(Boolean).join(' · ')
    row.append(meta)
    row.onclick = () => {
      this.onPick(r)
      this.hide()
    }
    return row
  }
}
