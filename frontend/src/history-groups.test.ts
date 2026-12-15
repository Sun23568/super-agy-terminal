import { describe, expect, test } from 'vitest'
import type { HistoryRecord } from './api'
import {
  HISTORY_PAGE_SIZE,
  dirDisplayName,
  getRemainingRecordCount,
  getVisibleRecordCount,
  groupHistoryByDir,
  isGroupCollapsed,
  loadMoreRecordCount,
  normalizeDirKey,
  toggleGroupKey,
} from './history-groups'

function rec(overrides: Partial<HistoryRecord> & { key: string }): HistoryRecord {
  return {
    convId: 'c1',
    name: overrides.key,
    color: '#2b6cb0',
    dir: 'D:\\project\\superTer',
    paneId: 'p1',
    createdAt: '2026-12-01T10:00:00Z',
    closedAt: '2026-12-01T12:00:00Z',
    ...overrides,
  }
}

describe('dirDisplayName', () => {
  test('提取 Windows 路径最后一级目录名', () => {
    expect(dirDisplayName('D:\\project\\superTer')).toBe('superTer')
    expect(dirDisplayName('D:\\project\\superTer\\')).toBe('superTer')
  })

  test('提取 POSIX 路径最后一级目录名', () => {
    expect(dirDisplayName('/mnt/d/project/superTer')).toBe('superTer')
    expect(dirDisplayName('/mnt/d/project/superTer/')).toBe('superTer')
  })

  test('保留根目录显示', () => {
    expect(dirDisplayName('D:\\')).toBe('D:\\')
    expect(dirDisplayName('/')).toBe('/')
  })

  test('空目录显示为未指定目录', () => {
    expect(dirDisplayName('')).toBe('未指定目录')
    expect(dirDisplayName('   ')).toBe('未指定目录')
  })
})

describe('normalizeDirKey', () => {
  test('忽略大小写、斜杠方向与尾部斜杠', () => {
    expect(normalizeDirKey('D:\\Project\\superTer\\')).toBe('d:\\project\\superter')
    expect(normalizeDirKey('d:/project/superter')).toBe('d:\\project\\superter')
  })

  test('根目录与空目录归一化', () => {
    expect(normalizeDirKey('D:\\')).toBe('d:\\')
    expect(normalizeDirKey('d:/')).toBe('d:\\')
    expect(normalizeDirKey('/')).toBe('/')
    expect(normalizeDirKey('  ')).toBe('')
  })
})

describe('groupHistoryByDir', () => {
  test('空列表返回空数组', () => {
    expect(groupHistoryByDir([])).toEqual([])
  })

  test('按同一目录合并，组和组内均按最近关闭时间倒序', () => {
    const groups = groupHistoryByDir([
      rec({ key: 'a1', dir: 'D:\\project\\alpha', closedAt: '2026-12-01T10:00:00Z' }),
      rec({ key: 'b1', dir: 'D:\\project\\beta', closedAt: '2026-12-01T13:00:00Z' }),
      rec({ key: 'a2', dir: 'd:/project/alpha/', closedAt: '2026-12-01T14:00:00Z' }),
      rec({ key: 'b2', dir: 'D:\\project\\beta', closedAt: '2026-12-01T11:00:00Z' }),
    ])

    expect(groups.map((g) => g.label)).toEqual(['alpha', 'beta'])
    expect(groups[0].key).toBe('d:\\project\\alpha')
    expect(groups[0].fullPath).toBe('d:/project/alpha/')
    expect(groups[0].records.map((r) => r.key)).toEqual(['a2', 'a1'])
    expect(groups[1].key).toBe('d:\\project\\beta')
    expect(groups[1].fullPath).toBe('D:\\project\\beta')
    expect(groups[1].records.map((r) => r.key)).toEqual(['b1', 'b2'])
  })

  test('关闭时间相同时按 key 稳定排序', () => {
    const groups = groupHistoryByDir([
      rec({ key: 'k2', dir: 'D:\\work\\z', closedAt: '2026-12-01T12:00:00Z' }),
      rec({ key: 'k1', dir: 'D:\\work\\z', closedAt: '2026-12-01T12:00:00Z' }),
      rec({ key: 'k3', dir: 'D:\\work\\a', closedAt: '2026-12-01T12:00:00Z' }),
    ])

    expect(groups.map((g) => g.label)).toEqual(['a', 'z'])
    expect(groups[1].records.map((r) => r.key)).toEqual(['k1', 'k2'])
  })

  test('空目录归入未指定目录分组', () => {
    const groups = groupHistoryByDir([
      rec({ key: 'u1', dir: '', closedAt: '2026-12-01T12:00:00Z' }),
      rec({ key: 'u2', dir: '   ', closedAt: '2026-12-01T13:00:00Z' }),
    ])

    expect(groups).toHaveLength(1)
    expect(groups[0].key).toBe('')
    expect(groups[0].label).toBe('未指定目录')
    expect(groups[0].fullPath).toBe('')
    expect(groups[0].records.map((r) => r.key)).toEqual(['u2', 'u1'])
  })
})

describe('collapse state', () => {
  test('默认收起，切换后变为展开，再切换恢复收起', () => {
    const initial = new Set<string>()
    expect(isGroupCollapsed('d:\\project\\superter', initial, false)).toBe(true)

    const expanded = toggleGroupKey(initial, 'd:\\project\\superter')
    expect(initial.size).toBe(0)
    expect(isGroupCollapsed('d:\\project\\superter', expanded, false)).toBe(false)

    const collapsedAgain = toggleGroupKey(expanded, 'd:\\project\\superter')
    expect(isGroupCollapsed('d:\\project\\superter', collapsedAgain, false)).toBe(true)
  })

  test('搜索时自动展开默认收起的分组，且不影响原展开集合', () => {
    const expanded = new Set<string>()
    expect(isGroupCollapsed('d:\\project\\superter', expanded, true)).toBe(false)
    expect(isGroupCollapsed('d:\\project\\superter', expanded, false)).toBe(true)
  })

  test('搜索期间手动收起仅影响本次搜索态，不影响非搜索展开集合', () => {
    const expanded = new Set<string>(['d:\\project\\superter'])
    const duringSearch = toggleGroupKey(new Set<string>(), 'd:\\project\\superter')
    expect(isGroupCollapsed('d:\\project\\superter', expanded, true, duringSearch)).toBe(true)
    expect(isGroupCollapsed('d:\\project\\superter', expanded, false, duringSearch)).toBe(false)
  })
})

describe('pagination helpers', () => {
  test('每次默认最多展示 5 条并按 5 条递增加载', () => {
    expect(HISTORY_PAGE_SIZE).toBe(5)
    expect(getVisibleRecordCount(0)).toBe(0)
    expect(getRemainingRecordCount(0)).toBe(0)

    expect(getVisibleRecordCount(3)).toBe(3)
    expect(getRemainingRecordCount(3)).toBe(0)

    expect(getVisibleRecordCount(5)).toBe(5)
    expect(getRemainingRecordCount(5)).toBe(0)

    expect(getVisibleRecordCount(12)).toBe(5)
    expect(getRemainingRecordCount(12)).toBe(7)

    const second = loadMoreRecordCount(12)
    expect(second).toBe(10)
    expect(getVisibleRecordCount(12, second)).toBe(10)
    expect(getRemainingRecordCount(12, second)).toBe(2)

    const third = loadMoreRecordCount(12, second)
    expect(third).toBe(12)
    expect(getVisibleRecordCount(12, third)).toBe(12)
    expect(getRemainingRecordCount(12, third)).toBe(0)
  })

  test('总数减少时可见数量不超过总数', () => {
    expect(getVisibleRecordCount(7, 10)).toBe(7)
    expect(getRemainingRecordCount(7, 10)).toBe(0)
  })
})
