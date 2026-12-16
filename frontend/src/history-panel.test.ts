import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import type { HistoryRecord } from './api'

class FakeClassList {
  private set = new Set<string>()
  constructor(private onChange: (val: string) => void) {}
  setFromString(val: string) {
    this.set = new Set(val.split(/\s+/).filter(Boolean))
  }
  add(...tokens: string[]) {
    for (const t of tokens) this.set.add(t)
    this.sync()
  }
  remove(...tokens: string[]) {
    for (const t of tokens) this.set.delete(t)
    this.sync()
  }
  contains(token: string): boolean {
    return this.set.has(token)
  }
  private sync() {
    this.onChange([...this.set].join(' '))
  }
}

class FakeElement {
  tagName: string
  parent: FakeElement | null = null
  children: FakeElement[] = []
  private _className = ''
  classList: FakeClassList
  style: Record<string, string> = {}
  attrs = new Map<string, string>()
  textContent = ''
  title = ''
  value = ''
  placeholder = ''
  type = ''
  scrollTop = 0
  onclick: ((e: any) => void) | null = null
  private listeners = new Map<string, Array<(e: any) => void>>()

  constructor(tag: string) {
    this.tagName = tag.toUpperCase()
    this.classList = new FakeClassList((v) => {
      this._className = v
    })
  }

  get className(): string {
    return this._className
  }
  set className(val: string) {
    this._className = val
    this.classList.setFromString(val)
  }

  append(...nodes: FakeElement[]) {
    for (const n of nodes) {
      n.parent = this
      this.children.push(n)
    }
  }

  replaceChildren(...nodes: FakeElement[]) {
    for (const c of this.children) c.parent = null
    this.children = []
    if (nodes.length === 0) this.scrollTop = 0
    this.append(...nodes)
  }

  setAttribute(k: string, v: string) {
    this.attrs.set(k, v)
  }
  getAttribute(k: string): string | null {
    return this.attrs.get(k) ?? null
  }

  addEventListener(type: string, fn: (e: any) => void) {
    const arr = this.listeners.get(type) ?? []
    arr.push(fn)
    this.listeners.set(type, arr)
  }

  dispatch(type: string, event: any = {}) {
    for (const fn of this.listeners.get(type) ?? []) fn(event)
  }

  click(event: any = { stopPropagation() {} }) {
    this.onclick?.(event)
  }

  focus() {}

  querySelector(selector: string): FakeElement | null {
    if (selector === '.history-group:not(.collapsed) .history-item') {
      const openGroups = this.findAll(
        (el) => el.classList.contains('history-group') && !el.classList.contains('collapsed'),
      )
      for (const g of openGroups) {
        const item = g.findAll((el) => el.classList.contains('history-item'))[0]
        if (item) return item
      }
    }
    return null
  }

  findAll(pred: (el: FakeElement) => boolean): FakeElement[] {
    const out: FakeElement[] = []
    const walk = (n: FakeElement) => {
      if (pred(n)) out.push(n)
      for (const c of n.children) walk(c)
    }
    walk(this)
    return out
  }
}

function makeRecords(dir: string, count: number, prefix = 'rec'): HistoryRecord[] {
  const out: HistoryRecord[] = []
  for (let i = 1; i <= count; i++) {
    const minute = String(i).padStart(2, '0')
    out.push({
      key: `${prefix}-${i}`,
      convId: `conv-${prefix}-${i}`,
      name: `${prefix}-${i}`,
      color: '#2b6cb0',
      dir,
      paneId: `p-${prefix}-${i}`,
      createdAt: `2026-12-01T10:${minute}:00Z`,
      closedAt: `2026-12-01T12:${minute}:00Z`,
    })
  }
  return out
}

async function flushMicrotasks() {
  for (let i = 0; i < 6; i++) {
    await Promise.resolve()
  }
}

describe('HistoryPanel behavior', () => {
  let mockListHistory: ReturnType<typeof vi.fn<(q: string) => Promise<HistoryRecord[]>>>
  let mockDeleteHistory: ReturnType<typeof vi.fn<(key: string) => Promise<void>>>
  let mockDeleteHistoryDir: ReturnType<typeof vi.fn<(dir: string) => Promise<number>>>
  let mockDeleteHistoryBatch: ReturnType<typeof vi.fn<(keys: string[]) => Promise<number>>>
  let mockConfirm: ReturnType<typeof vi.fn<(msg: string) => boolean>>

  beforeEach(() => {
    vi.useFakeTimers()
    ;(globalThis as any).document = {
      createElement: (tag: string) => new FakeElement(tag),
    }
    mockListHistory = vi.fn<(q: string) => Promise<HistoryRecord[]>>()
    mockDeleteHistory = vi.fn<(key: string) => Promise<void>>()
    mockDeleteHistoryDir = vi.fn<(dir: string) => Promise<number>>()
    mockDeleteHistoryBatch = vi.fn<(keys: string[]) => Promise<number>>()
    mockConfirm = vi.fn<(msg: string) => boolean>(() => true)
    ;(globalThis as any).window = {
      setTimeout: globalThis.setTimeout.bind(globalThis),
      clearTimeout: globalThis.clearTimeout.bind(globalThis),
      confirm: (msg: string) => mockConfirm(msg),
      go: {
        main: {
          App: {
            ListHistory: (q: string) => mockListHistory(q),
            DeleteHistory: (key: string) => mockDeleteHistory(key),
            DeleteHistoryDir: (dir: string) => mockDeleteHistoryDir(dir),
            DeleteHistoryBatch: (keys: string[]) => mockDeleteHistoryBatch(keys),
          },
        },
      },
    }
  })

  afterEach(() => {
    vi.useRealTimers()
    delete (globalThis as any).document
    delete (globalThis as any).window
  })

  test('打开历史面板时所有目录分组默认收起，且仅在展开后按每次最多 5 条加载', async () => {
    const { HistoryPanel } = await import('./history-panel')
    const recs = [
      ...makeRecords('D:\\project\\alpha', 12, 'a'),
      ...makeRecords('D:\\project\\beta', 3, 'b'),
    ]
    mockListHistory.mockResolvedValue(recs)

    const panel = new HistoryPanel(() => {}, () => {})
    const root = panel.el as unknown as FakeElement
    panel.show()
    await flushMicrotasks()

    // Initially all groups are collapsed with 0 rendered items
    const groups = root.findAll((el) => el.classList.contains('history-group'))
    expect(groups).toHaveLength(2)
    expect(groups.every((g) => g.classList.contains('collapsed'))).toBe(true)
    expect(root.findAll((el) => el.classList.contains('history-item'))).toHaveLength(0)

    const alphaHead = groups[0].findAll((el) => el.classList.contains('history-group-head'))[0]
    expect(alphaHead.getAttribute('aria-expanded')).toBe('false')
    const alphaCount = groups[0].findAll((el) => el.classList.contains('history-group-count'))[0]
    expect(alphaCount.textContent).toBe('12')

    // Expand alpha: shows 5 items + "加载更多（剩余 7 条）"
    alphaHead.click()
    let openGroups = root.findAll((el) => el.classList.contains('history-group'))
    expect(openGroups[0].classList.contains('collapsed')).toBe(false)
    expect(openGroups[1].classList.contains('collapsed')).toBe(true)
    expect(openGroups[0].findAll((el) => el.classList.contains('history-item'))).toHaveLength(5)
    let moreBtn = openGroups[0].findAll((el) => el.classList.contains('history-more'))[0]
    expect(moreBtn).toBeDefined()
    expect(moreBtn.textContent).toBe('加载更多（剩余 7 条）')

    // Preserve scroll position when loading next 5 items
    const listEl = root.findAll((el) => el.classList.contains('history-list'))[0]
    listEl.scrollTop = 96

    // Click "加载更多" -> 10 items + "加载更多（剩余 2 条）"
    moreBtn.click()
    expect(listEl.scrollTop).toBe(96)
    openGroups = root.findAll((el) => el.classList.contains('history-group'))
    expect(openGroups[0].findAll((el) => el.classList.contains('history-item'))).toHaveLength(10)
    moreBtn = openGroups[0].findAll((el) => el.classList.contains('history-more'))[0]
    expect(moreBtn.textContent).toBe('加载更多（剩余 2 条）')

    // Click "加载更多" again -> all 12 items, no more button
    moreBtn.click()
    openGroups = root.findAll((el) => el.classList.contains('history-group'))
    expect(openGroups[0].findAll((el) => el.classList.contains('history-item'))).toHaveLength(12)
    expect(openGroups[0].findAll((el) => el.classList.contains('history-more'))).toHaveLength(0)

    // Collapse then re-expand alpha: resets back to 5 items
    openGroups[0].findAll((el) => el.classList.contains('history-group-head'))[0].click()
    openGroups = root.findAll((el) => el.classList.contains('history-group'))
    expect(openGroups[0].classList.contains('collapsed')).toBe(true)

    openGroups[0].findAll((el) => el.classList.contains('history-group-head'))[0].click()
    openGroups = root.findAll((el) => el.classList.contains('history-group'))
    expect(openGroups[0].findAll((el) => el.classList.contains('history-item'))).toHaveLength(5)
    expect(openGroups[0].findAll((el) => el.classList.contains('history-more'))[0].textContent).toBe(
      '加载更多（剩余 7 条）',
    )

    // Expand beta (3 items <= 5): renders 3 items with no "加载更多" button
    openGroups[1].findAll((el) => el.classList.contains('history-group-head'))[0].click()
    openGroups = root.findAll((el) => el.classList.contains('history-group'))
    expect(openGroups[1].findAll((el) => el.classList.contains('history-item'))).toHaveLength(3)
    expect(openGroups[1].findAll((el) => el.classList.contains('history-more'))).toHaveLength(0)
  })

  test('关闭并重新打开面板后重置为全部默认收起', async () => {
    const { HistoryPanel } = await import('./history-panel')
    mockListHistory.mockResolvedValue(makeRecords('D:\\project\\alpha', 8, 'a'))

    const panel = new HistoryPanel(() => {}, () => {})
    const root = panel.el as unknown as FakeElement
    panel.show()
    await flushMicrotasks()

    root.findAll((el) => el.classList.contains('history-group-head'))[0].click()
    expect(root.findAll((el) => el.classList.contains('history-item'))).toHaveLength(5)

    panel.hide()
    panel.show()
    await flushMicrotasks()

    const group = root.findAll((el) => el.classList.contains('history-group'))[0]
    expect(group.classList.contains('collapsed')).toBe(true)
    expect(root.findAll((el) => el.classList.contains('history-item'))).toHaveLength(0)
  })

  test('搜索时自动展开命中分组且每组仍按最多 5 条分批加载', async () => {
    const { HistoryPanel } = await import('./history-panel')
    const recs = makeRecords('D:\\project\\alpha', 7, 'task')
    mockListHistory.mockResolvedValue(recs)

    const panel = new HistoryPanel(() => {}, () => {})
    const root = panel.el as unknown as FakeElement
    panel.show()
    await flushMicrotasks()

    const input = root.findAll((el) => el.tagName === 'INPUT')[0]
    input.value = 'task'
    input.dispatch('input')
    vi.advanceTimersByTime(150)
    await flushMicrotasks()

    expect(root.findAll((el) => el.classList.contains('history-item'))).toHaveLength(5)
    const moreBtn = root.findAll((el) => el.classList.contains('history-more'))[0]
    expect(moreBtn.textContent).toBe('加载更多（剩余 2 条）')

    moreBtn.click()
    expect(root.findAll((el) => el.classList.contains('history-item'))).toHaveLength(7)
    expect(root.findAll((el) => el.classList.contains('history-more'))).toHaveLength(0)

    // Clear search -> returns to default collapsed state
    input.value = ''
    input.dispatch('input')
    vi.advanceTimersByTime(150)
    await flushMicrotasks()

    expect(root.findAll((el) => el.classList.contains('history-group'))[0].classList.contains('collapsed')).toBe(true)
    expect(root.findAll((el) => el.classList.contains('history-item'))).toHaveLength(0)
  })

  test('删除条目刷新列表时保留当前分组展开状态与已加载数量', async () => {
    const { HistoryPanel } = await import('./history-panel')
    const initial = makeRecords('D:\\project\\alpha', 11, 'a')
    const afterDelete = initial.slice(0, 10)
    mockListHistory.mockResolvedValueOnce(initial).mockResolvedValueOnce(afterDelete)
    mockDeleteHistory.mockResolvedValue(undefined)

    const panel = new HistoryPanel(() => {}, () => {})
    const root = panel.el as unknown as FakeElement
    panel.show()
    await flushMicrotasks()

    root.findAll((el) => el.classList.contains('history-group-head'))[0].click()
    root.findAll((el) => el.classList.contains('history-more'))[0].click()
    expect(root.findAll((el) => el.classList.contains('history-item'))).toHaveLength(10)

    const delBtn = root.findAll((el) => el.classList.contains('history-del'))[0]
    delBtn.click({ stopPropagation() {} })
    await flushMicrotasks()

    expect(mockDeleteHistory).toHaveBeenCalledTimes(1)
    expect(root.findAll((el) => el.classList.contains('history-group'))[0].classList.contains('collapsed')).toBe(false)
    expect(root.findAll((el) => el.classList.contains('history-item'))).toHaveLength(10)
    expect(root.findAll((el) => el.classList.contains('history-more'))).toHaveLength(0)
  })

  test('非搜索态可直接删除整个目录分组（收起状态也可删除）并刷新列表', async () => {
    const { HistoryPanel } = await import('./history-panel')
    const alphaRecs = makeRecords('D:\\project\\alpha', 3, 'a')
    const betaRecs = makeRecords('D:\\project\\beta', 2, 'b')
    mockListHistory
      .mockResolvedValueOnce([...alphaRecs, ...betaRecs])
      .mockResolvedValueOnce(betaRecs)
    mockDeleteHistoryDir.mockResolvedValue(3)

    const onPick = vi.fn()
    const panel = new HistoryPanel(onPick, () => {})
    const root = panel.el as unknown as FakeElement
    panel.show()
    await flushMicrotasks()

    const groups = root.findAll((el) => el.classList.contains('history-group'))
    expect(groups).toHaveLength(2)
    expect(groups[0].classList.contains('collapsed')).toBe(true)

    const delGroupBtn = groups[0].findAll((el) => el.classList.contains('history-group-del'))[0]
    expect(delGroupBtn).toBeDefined()
    expect(delGroupBtn.textContent).toBe('删除')

    const stopPropagation = vi.fn()
    delGroupBtn.click({ stopPropagation })
    await flushMicrotasks()

    expect(stopPropagation).toHaveBeenCalledTimes(1)
    expect(mockConfirm).toHaveBeenCalledTimes(1)
    expect(mockConfirm.mock.calls[0][0]).toContain('alpha')
    expect(mockConfirm.mock.calls[0][0]).toContain('3')
    expect(mockDeleteHistoryDir).toHaveBeenCalledWith('D:\\project\\alpha')
    expect(mockDeleteHistoryBatch).not.toHaveBeenCalled()
    expect(onPick).not.toHaveBeenCalled()

    const remainingGroups = root.findAll((el) => el.classList.contains('history-group'))
    expect(remainingGroups).toHaveLength(1)
    expect(remainingGroups[0].findAll((el) => el.classList.contains('history-group-name'))[0].textContent).toBe('beta')
  })

  test('取消确认时不删除目录或对话', async () => {
    const { HistoryPanel } = await import('./history-panel')
    mockListHistory.mockResolvedValue(makeRecords('D:\\project\\alpha', 2, 'a'))
    mockConfirm.mockReturnValue(false)

    const panel = new HistoryPanel(() => {}, () => {})
    const root = panel.el as unknown as FakeElement
    panel.show()
    await flushMicrotasks()

    // Cancel group delete
    root.findAll((el) => el.classList.contains('history-group-del'))[0].click({ stopPropagation() {} })
    await flushMicrotasks()
    expect(mockDeleteHistoryDir).not.toHaveBeenCalled()

    // Expand and cancel conversation delete
    root.findAll((el) => el.classList.contains('history-group-head'))[0].click()
    root.findAll((el) => el.classList.contains('history-del'))[0].click({ stopPropagation() {} })
    await flushMicrotasks()
    expect(mockDeleteHistory).not.toHaveBeenCalled()
    expect(root.findAll((el) => el.classList.contains('history-item'))).toHaveLength(2)
  })

  test('未指定目录分组支持整组删除', async () => {
    const { HistoryPanel } = await import('./history-panel')
    mockListHistory.mockResolvedValueOnce(makeRecords('', 2, 'u')).mockResolvedValueOnce([])
    mockDeleteHistoryDir.mockResolvedValue(2)

    const panel = new HistoryPanel(() => {}, () => {})
    const root = panel.el as unknown as FakeElement
    panel.show()
    await flushMicrotasks()

    root.findAll((el) => el.classList.contains('history-group-del'))[0].click({ stopPropagation() {} })
    await flushMicrotasks()

    expect(mockConfirm.mock.calls[0][0]).toContain('未指定目录')
    expect(mockDeleteHistoryDir).toHaveBeenCalledWith('')
    expect(root.findAll((el) => el.classList.contains('history-empty'))).toHaveLength(1)
  })

  test('搜索态删除目录分组仅删除当前命中的对话条目', async () => {
    const { HistoryPanel } = await import('./history-panel')
    const allRecs = makeRecords('D:\\project\\alpha', 4, 'task')
    const matched = allRecs.slice(0, 2)
    mockListHistory
      .mockResolvedValueOnce(allRecs)
      .mockResolvedValueOnce(matched)
      .mockResolvedValueOnce([])
    mockDeleteHistoryBatch.mockResolvedValue(2)

    const panel = new HistoryPanel(() => {}, () => {})
    const root = panel.el as unknown as FakeElement
    panel.show()
    await flushMicrotasks()

    const input = root.findAll((el) => el.tagName === 'INPUT')[0]
    input.value = 'task'
    input.dispatch('input')
    vi.advanceTimersByTime(150)
    await flushMicrotasks()

    const delGroupBtn = root.findAll((el) => el.classList.contains('history-group-del'))[0]
    delGroupBtn.click({ stopPropagation() {} })
    await flushMicrotasks()

    expect(mockConfirm.mock.calls[0][0]).toContain('当前匹配')
    expect(mockDeleteHistoryDir).not.toHaveBeenCalled()
    expect(mockDeleteHistoryBatch).toHaveBeenCalledWith(['task-2', 'task-1'])
  })

  test('删除失败时触发错误回调且恢复可继续删除状态', async () => {
    const { HistoryPanel } = await import('./history-panel')
    const recs = makeRecords('D:\\project\\alpha', 2, 'a')
    mockListHistory.mockResolvedValue(recs)
    mockDeleteHistoryDir.mockRejectedValueOnce(new Error('disk full')).mockResolvedValueOnce(2)

    const onError = vi.fn()
    const panel = new HistoryPanel(() => {}, () => {}, onError)
    const root = panel.el as unknown as FakeElement
    panel.show()
    await flushMicrotasks()

    const delGroupBtn = root.findAll((el) => el.classList.contains('history-group-del'))[0]
    delGroupBtn.click({ stopPropagation() {} })
    await flushMicrotasks()

    expect(onError).toHaveBeenCalledWith('删除失败：disk full')

    // Subsequent delete still works after failure
    delGroupBtn.click({ stopPropagation() {} })
    await flushMicrotasks()
    expect(mockDeleteHistoryDir).toHaveBeenCalledTimes(2)
  })
})
