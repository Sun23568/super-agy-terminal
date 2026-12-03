import { describe, expect, test } from 'vitest'
import type { HistoryRecord } from './api'
import {
  dirDisplayName,
  groupHistoryByDir,
  isGroupCollapsed,
  loadCollapsedKeys,
  normalizeDirKey,
  saveCollapsedKeys,
  toggleCollapsedKey,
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
  test('默认展开，切换后变为收起，再切换恢复展开', () => {
    const initial = new Set<string>()
    expect(isGroupCollapsed('d:\\project\\superter', initial, false)).toBe(false)

    const collapsed = toggleCollapsedKey(initial, 'd:\\project\\superter')
    expect(initial.size).toBe(0)
    expect(isGroupCollapsed('d:\\project\\superter', collapsed, false)).toBe(true)

    const expanded = toggleCollapsedKey(collapsed, 'd:\\project\\superter')
    expect(isGroupCollapsed('d:\\project\\superter', expanded, false)).toBe(false)
  })

  test('搜索时自动展开已收起的分组，且不修改原收起集合', () => {
    const collapsed = new Set<string>(['d:\\project\\superter'])
    expect(isGroupCollapsed('d:\\project\\superter', collapsed, true)).toBe(false)
    expect(isGroupCollapsed('d:\\project\\superter', collapsed, false)).toBe(true)
  })

  test('搜索期间手动收起仅影响本次搜索态，不影响已记住的收起集合', () => {
    const persisted = new Set<string>()
    const duringSearch = toggleCollapsedKey(new Set<string>(), 'd:\\project\\superter')
    expect(isGroupCollapsed('d:\\project\\superter', persisted, true, duringSearch)).toBe(true)
    expect(isGroupCollapsed('d:\\project\\superter', persisted, false, duringSearch)).toBe(false)
  })

  test('持久化读写收起状态并容错处理异常数据', () => {
    const map = new Map<string, string>()
    const fakeStorage = {
      getItem: (k: string) => map.get(k) ?? null,
      setItem: (k: string, v: string) => {
        map.set(k, v)
      },
    }

    saveCollapsedKeys(new Set(['d:\\a', 'd:\\b']), fakeStorage)
    expect([...loadCollapsedKeys(fakeStorage)].sort()).toEqual(['d:\\a', 'd:\\b'])

    map.set('superter.history.collapsed', '{broken json')
    expect(loadCollapsedKeys(fakeStorage).size).toBe(0)

    map.set('superter.history.collapsed', '"not-an-array"')
    expect(loadCollapsedKeys(fakeStorage).size).toBe(0)

    const throwingStorage = {
      getItem: () => {
        throw new Error('blocked')
      },
      setItem: () => {
        throw new Error('quota')
      },
    }
    expect(loadCollapsedKeys(throwingStorage).size).toBe(0)
    expect(() => saveCollapsedKeys(new Set(['d:\\a']), throwingStorage)).not.toThrow()
  })
})
