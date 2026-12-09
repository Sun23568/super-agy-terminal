import { describe, expect, test } from 'vitest'
import {
  clampActiveIndex,
  dirPickerLabels,
  filterDirItems,
  moveActiveIndex,
  toDirItems,
  type DirItem,
  type DirPickerPurpose,
  type PickerMode,
} from './dir-picker-model'

describe('dir-picker-model types', () => {
  test('导出 PickerMode 与 DirItem 类型', () => {
    const modeRecent: PickerMode = 'recent'
    const modeAdd: PickerMode = 'add'
    const item: DirItem = {
      path: 'D:\\project\\superTer',
      label: 'superTer',
      key: 'd:\\project\\superter',
    }
    expect([modeRecent, modeAdd]).toEqual(['recent', 'add'])
    expect(item.label).toBe('superTer')
  })
})

describe('toDirItems', () => {
  test('过滤空串与纯空白，并按 trimmed 产出 path/label/key', () => {
    const items = toDirItems([
      '',
      '   ',
      '  D:\\project\\superTer  ',
      '/mnt/d/work/demo/',
      'D:\\',
    ])

    expect(items).toEqual([
      {
        path: 'D:\\project\\superTer',
        label: 'superTer',
        key: 'd:\\project\\superter',
      },
      {
        path: '/mnt/d/work/demo/',
        label: 'demo',
        key: '\\mnt\\d\\work\\demo',
      },
      {
        path: 'D:\\',
        label: 'D:\\',
        key: 'd:\\',
      },
    ])
  })

  test('按 normalizeDirKey 去重并保留首次出现的项', () => {
    const items = toDirItems([
      'D:\\Project\\Alpha',
      'd:/project/alpha/',
      '  D:\\project\\alpha  ',
      'D:\\Project\\Beta',
      'd:\\project\\beta\\',
    ])

    expect(items).toEqual([
      {
        path: 'D:\\Project\\Alpha',
        label: 'Alpha',
        key: 'd:\\project\\alpha',
      },
      {
        path: 'D:\\Project\\Beta',
        label: 'Beta',
        key: 'd:\\project\\beta',
      },
    ])
  })
})

describe('filterDirItems', () => {
  const items = toDirItems([
    'D:\\project\\superTer',
    'D:\\work\\other-app',
    '/home/dev/tools',
  ])

  test('空查询或纯空白查询返回全部项', () => {
    expect(filterDirItems(items, '')).toEqual(items)
    expect(filterDirItems(items, '   ')).toEqual(items)
  })

  test('忽略大小写匹配 label 或完整 path 的子串', () => {
    expect(filterDirItems(items, 'SUPERTER').map((item) => item.label)).toEqual(['superTer'])
    expect(filterDirItems(items, 'D:\\WORK').map((item) => item.label)).toEqual(['other-app'])
    expect(filterDirItems(items, '/HOME/DEV').map((item) => item.label)).toEqual(['tools'])
    expect(filterDirItems(items, '  app  ').map((item) => item.label)).toEqual(['other-app'])
  })

  test('无匹配返回空数组', () => {
    expect(filterDirItems(items, 'non-existent')).toEqual([])
  })
})

describe('moveActiveIndex', () => {
  test('count <= 0 返回 -1', () => {
    expect(moveActiveIndex(0, 1, 0)).toBe(-1)
    expect(moveActiveIndex(-1, -1, 0)).toBe(-1)
    expect(moveActiveIndex(0, 1, -2)).toBe(-1)
  })

  test('current < 0 时向下选 0，向上选 count - 1', () => {
    expect(moveActiveIndex(-1, 1, 3)).toBe(0)
    expect(moveActiveIndex(-1, -1, 3)).toBe(2)
    expect(moveActiveIndex(-5, 2, 1)).toBe(0)
    expect(moveActiveIndex(-5, -2, 1)).toBe(0)
  })

  test('正常范围内循环上下移动', () => {
    expect(moveActiveIndex(0, 1, 3)).toBe(1)
    expect(moveActiveIndex(1, 1, 3)).toBe(2)
    expect(moveActiveIndex(2, 1, 3)).toBe(0)
    expect(moveActiveIndex(0, -1, 3)).toBe(2)
    expect(moveActiveIndex(2, -1, 3)).toBe(1)
    expect(moveActiveIndex(0, 1, 1)).toBe(0)
    expect(moveActiveIndex(0, -1, 1)).toBe(0)
  })
})

describe('clampActiveIndex', () => {
  test('count <= 0 返回 -1', () => {
    expect(clampActiveIndex(0, 0)).toBe(-1)
    expect(clampActiveIndex(-1, 0)).toBe(-1)
    expect(clampActiveIndex(2, -3)).toBe(-1)
  })

  test('current < 0 返回 0，current >= count 夹紧到 count - 1', () => {
    expect(clampActiveIndex(-1, 3)).toBe(0)
    expect(clampActiveIndex(-10, 1)).toBe(0)
    expect(clampActiveIndex(3, 3)).toBe(2)
    expect(clampActiveIndex(99, 3)).toBe(2)
  })

  test('有效范围内的索引保持不变', () => {
    expect(clampActiveIndex(0, 3)).toBe(0)
    expect(clampActiveIndex(1, 3)).toBe(1)
    expect(clampActiveIndex(2, 3)).toBe(2)
  })
})

describe('dirPickerLabels', () => {
  test('returns distinct titles and submit button labels for new vs change purpose', () => {
    const pNew: DirPickerPurpose = 'new'
    const pChange: DirPickerPurpose = 'change'
    expect(dirPickerLabels(pNew)).toEqual({ title: '选择目录', submitLabel: '打开' })
    expect(dirPickerLabels(pChange)).toEqual({ title: '更改工作目录', submitLabel: '切换' })
  })
})
