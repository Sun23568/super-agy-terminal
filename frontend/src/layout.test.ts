import { describe, expect, test } from 'vitest'
import { balance, insertPane, leaves, movePane, neighbor, rects, removePane, setRatio, splitPane, type Node } from './layout'

const L = (id: string): Node => ({ kind: 'leaf', paneId: id })

describe('layout', () => {
  test('连续恢复五个任务时按窗口大小分配可读窗格', () => {
    let root: Node | null = null
    for (const id of ['a', 'b', 'c', 'd', 'e']) {
      root = insertPane(root, id, 1200, 714, false, null, 'auto')
    }
    expect(leaves(root)).toEqual(['a', 'b', 'c', 'd', 'e'])
    for (const { w, h } of rects(root, { x: 0, y: 0, w: 1200, h: 714 }).values()) {
      expect(w).toBeGreaterThanOrEqual(399)
      expect(h).toBeGreaterThanOrEqual(230)
    }
    expect(balance([], 800, 500)).toBeNull()
  })

  test('手动调整后仅在较大的窗格上分屏', () => {
    const root = setRatio(splitPane(L('a'), 'a', 'b', 'row'), [], 0.7)
    const next = insertPane(root, 'c', 1200, 700, true, 'b', 'auto')
    expect(rects(next).get('b')).toEqual(rects(root).get('b'))
    expect(leaves(next)).toEqual(['a', 'c', 'b'])
  })
  test('首个格子成为根', () => {
    expect(splitPane(null, null, 'p1', 'row')).toEqual(L('p1'))
  })

  test('切分目标格子', () => {
    expect(splitPane(L('p1'), 'p1', 'p2', 'row')).toEqual({ kind: 'split', dir: 'row', ratio: 0.5, a: L('p1'), b: L('p2') })
  })

  test('切分嵌套目标', () => {
    let r = splitPane(L('p1'), 'p1', 'p2', 'row')
    r = splitPane(r, 'p2', 'p3', 'col')
    expect(leaves(r)).toEqual(['p1', 'p2', 'p3'])
    expect(r).toEqual({ kind: 'split', dir: 'row', ratio: 0.5, a: L('p1'), b: { kind: 'split', dir: 'col', ratio: 0.5, a: L('p2'), b: L('p3') } })
  })

  test('删除后兄弟上提', () => {
    let r = splitPane(L('p1'), 'p1', 'p2', 'row')
    r = splitPane(r, 'p2', 'p3', 'col')
    expect(removePane(r, 'p2')).toEqual({ kind: 'split', dir: 'row', ratio: 0.5, a: L('p1'), b: L('p3') })
  })

  test('删除最后一个返回 null', () => {
    expect(removePane(L('p1'), 'p1')).toBeNull()
  })

  test('移动到目标左侧', () => {
    let r = splitPane(L('p1'), 'p1', 'p2', 'row')
    r = splitPane(r, 'p2', 'p3', 'row')
    r = movePane(r, 'p3', 'p1', 'left')
    expect(leaves(r)).toEqual(['p3', 'p1', 'p2'])
  })

  test('移动到自身不变', () => {
    const r = splitPane(L('p1'), 'p1', 'p2', 'row')
    expect(movePane(r, 'p1', 'p1', 'left')).toEqual(r)
  })

  test('ratio 被夹紧', () => {
    const r = splitPane(L('p1'), 'p1', 'p2', 'row')
    expect((setRatio(r, [], 0.02) as any).ratio).toBe(0.1)
    expect((setRatio(r, [], 0.99) as any).ratio).toBe(0.9)
  })

  test('neighbor 方向', () => {
    let r = splitPane(L('p1'), 'p1', 'p2', 'row')
    r = splitPane(r, 'p2', 'p3', 'col')
    expect(neighbor(r, 'p1', 'right')).toBe('p2')
    expect(neighbor(r, 'p3', 'up')).toBe('p2')
    expect(neighbor(r, 'p3', 'left')).toBe('p1')
    expect(neighbor(r, 'p1', 'left')).toBeNull()
  })
})
