import type { HistoryRecord } from './api'

export const COLLAPSED_STORAGE_KEY = 'superter.history.collapsed'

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
  collapsedKeys: ReadonlySet<string>,
  isSearching: boolean,
  searchCollapsedKeys?: ReadonlySet<string>,
): boolean {
  return isSearching ? Boolean(searchCollapsedKeys?.has(groupKey)) : collapsedKeys.has(groupKey)
}

export function toggleCollapsedKey(
  collapsedKeys: ReadonlySet<string>,
  groupKey: string,
): Set<string> {
  const next = new Set(collapsedKeys)
  if (next.has(groupKey)) next.delete(groupKey)
  else next.add(groupKey)
  return next
}

export function loadCollapsedKeys(storage?: Pick<Storage, 'getItem'>): Set<string> {
  const store = storage ?? (typeof localStorage !== 'undefined' ? localStorage : undefined)
  if (!store) return new Set()
  try {
    const raw = store.getItem(COLLAPSED_STORAGE_KEY)
    if (!raw) return new Set()
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return new Set()
    return new Set(parsed.filter((item): item is string => typeof item === 'string'))
  } catch {
    return new Set()
  }
}

export function saveCollapsedKeys(
  keys: ReadonlySet<string>,
  storage?: Pick<Storage, 'setItem'>,
): void {
  const store = storage ?? (typeof localStorage !== 'undefined' ? localStorage : undefined)
  if (!store) return
  try {
    store.setItem(COLLAPSED_STORAGE_KEY, JSON.stringify([...keys]))
  } catch {
    // ignore storage write failures
  }
}
