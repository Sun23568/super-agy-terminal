import type { HistoryRecord } from './api'

export const HISTORY_PAGE_SIZE = 5

export type HistoryGroup = {
  key: string
  label: string
  fullPath: string
  records: HistoryRecord[]
}

export function normalizeDirKey(dir: string): string {
  const trimmed = dir.trim()
  if (!trimmed) return ''
  if (/^[A-Za-z]:[\\/]+$/.test(trimmed)) return `${trimmed[0].toLowerCase()}:\\`
  if (/^\/+$/.test(trimmed)) return '/'
  return trimmed.replace(/\//g, '\\').replace(/\\+$/, '').toLowerCase()
}

export function dirDisplayName(dir: string): string {
  const trimmed = dir.trim()
  if (!trimmed) return '未指定目录'
  if (/^[A-Za-z]:[\\/]+$/.test(trimmed)) return `${trimmed[0]}:\\`
  if (/^\/+$/.test(trimmed)) return '/'
  const cleaned = trimmed.replace(/[\\/]+$/, '')
  const parts = cleaned.split(/[\\/]/).filter(Boolean)
  return parts[parts.length - 1] ?? cleaned
}

function closedAtMs(ts: string): number {
  const ms = Date.parse(ts)
  return Number.isNaN(ms) ? 0 : ms
}

function cmpString(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0
}

export function groupHistoryByDir(records: HistoryRecord[]): HistoryGroup[] {
  if (records.length === 0) return []

  const sorted = [...records].sort((a, b) => {
    const diff = closedAtMs(b.closedAt) - closedAtMs(a.closedAt)
    return diff !== 0 ? diff : cmpString(a.key, b.key)
  })

  const map = new Map<string, HistoryGroup & { latestMs: number }>()
  for (const r of sorted) {
    const key = normalizeDirKey(r.dir)
    const existing = map.get(key)
    if (existing) {
      existing.records.push(r)
    } else {
      map.set(key, {
        key,
        label: dirDisplayName(r.dir),
        fullPath: r.dir.trim(),
        records: [r],
        latestMs: closedAtMs(r.closedAt),
      })
    }
  }

  return [...map.values()]
    .sort((a, b) => {
      const diff = b.latestMs - a.latestMs
      return diff !== 0 ? diff : cmpString(a.key, b.key)
    })
    .map(({ latestMs: _latestMs, ...group }) => group)
}

export function isGroupCollapsed(
  groupKey: string,
  expandedKeys: ReadonlySet<string>,
  isSearching: boolean,
  searchCollapsedKeys?: ReadonlySet<string>,
): boolean {
  return isSearching ? Boolean(searchCollapsedKeys?.has(groupKey)) : !expandedKeys.has(groupKey)
}

export function toggleGroupKey(keys: ReadonlySet<string>, groupKey: string): Set<string> {
  const next = new Set(keys)
  if (next.has(groupKey)) next.delete(groupKey)
  else next.add(groupKey)
  return next
}

export function getVisibleRecordCount(
  total: number,
  loadedCount?: number,
  pageSize = HISTORY_PAGE_SIZE,
): number {
  if (total <= 0) return 0
  const limit = loadedCount !== undefined && loadedCount > 0 ? loadedCount : pageSize
  return Math.min(total, limit)
}

export function loadMoreRecordCount(
  total: number,
  currentLoaded?: number,
  pageSize = HISTORY_PAGE_SIZE,
): number {
  const current = getVisibleRecordCount(total, currentLoaded, pageSize)
  return Math.min(total, current + pageSize)
}

export function getRemainingRecordCount(
  total: number,
  loadedCount?: number,
  pageSize = HISTORY_PAGE_SIZE,
): number {
  return Math.max(0, total - getVisibleRecordCount(total, loadedCount, pageSize))
}
