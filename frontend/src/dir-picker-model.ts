import { dirDisplayName, normalizeDirKey } from './history-groups'

export type PickerMode = 'recent' | 'add'
export type DirPickerPurpose = 'new' | 'change'

export function dirPickerLabels(purpose: DirPickerPurpose): { title: string; submitLabel: string } {
  return purpose === 'change'
    ? { title: '更改工作目录', submitLabel: '切换' }
    : { title: '选择目录', submitLabel: '打开' }
}

export type DirItem = {
  path: string
  label: string
  key: string
}

/**
 * 将候选目录路径列表清洗为去重后的展示项，保留首次出现的条目。
 */
export function toDirItems(paths: string[]): DirItem[] {
  const seen = new Set<string>()
  const items: DirItem[] = []

  for (const raw of paths) {
    const trimmed = raw.trim()
    if (!trimmed) continue

    const key = normalizeDirKey(trimmed)
    if (seen.has(key)) continue
    seen.add(key)

    items.push({
      path: trimmed,
      label: dirDisplayName(trimmed),
      key,
    })
  }

  return items
}

/**
 * 按目录名或完整路径子串（忽略大小写）筛选目录列表。
 */
export function filterDirItems(items: DirItem[], query: string): DirItem[] {
  const needle = query.trim().toLowerCase()
  if (!needle) return items.slice()

  return items.filter(
    (item) =>
      item.label.toLowerCase().includes(needle) ||
      item.path.toLowerCase().includes(needle),
  )
}

/**
 * 在列表长度范围内循环移动当前激活项索引。
 */
export function moveActiveIndex(current: number, delta: number, count: number): number {
  if (count <= 0) return -1
  if (current < 0) {
    if (delta > 0) return 0
    if (delta < 0) return count - 1
    return -1
  }
  return (((current + delta) % count) + count) % count
}

/**
 * 将激活项索引夹紧到当前列表的有效范围内；列表为空时返回 -1。
 */
export function clampActiveIndex(current: number, count: number): number {
  if (count <= 0) return -1
  if (current < 0) return 0
  if (current >= count) return count - 1
  return current
}
