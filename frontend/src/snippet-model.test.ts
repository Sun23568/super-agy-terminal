import { describe, expect, test } from 'vitest'
import { clampIndex, filterSnippets, titleFromText } from './snippet-model'
import type { Snippet } from './api'

const list: Snippet[] = [
  { title: 'Review Code', text: 'please review the diff' },
  { title: '跑测试', text: 'run go test ./...' },
  { title: 'Commit', text: 'write a COMMIT message' },
]

describe('filterSnippets', () => {
  test('empty query returns all', () => {
    expect(filterSnippets(list, '')).toEqual(list)
    expect(filterSnippets(list, '   ')).toEqual(list)
  })
  test('matches title case-insensitively', () => {
    expect(filterSnippets(list, 'review code')).toEqual([list[0]])
  })
  test('matches text content case-insensitively', () => {
    expect(filterSnippets(list, 'GO TEST')).toEqual([list[1]])
    expect(filterSnippets(list, 'commit')).toEqual([list[2]])
  })
  test('no match returns empty', () => {
    expect(filterSnippets(list, 'zzz')).toEqual([])
  })
})

describe('clampIndex', () => {
  test('clamps above range to last', () => {
    expect(clampIndex(5, 3)).toBe(2)
  })
  test('returns -1 for empty list', () => {
    expect(clampIndex(0, 0)).toBe(-1)
  })
  test('clamps negative to 0', () => {
    expect(clampIndex(-1, 3)).toBe(0)
  })
  test('keeps in-range index', () => {
    expect(clampIndex(1, 3)).toBe(1)
  })
})

describe('titleFromText', () => {
  test('takes first line, up to 20 characters', () => {
    expect(titleFromText('  hello world\nsecond line')).toBe('hello world')
    expect(titleFromText('一二三四五六七八九十一二三四五六七八九十多余')).toBe('一二三四五六七八九十一二三四五六七八九十')
    expect(titleFromText('')).toBe('')
  })
})
