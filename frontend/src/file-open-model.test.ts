import { describe, expect, test } from 'vitest'
import { addRules, filterRules, isProtectedExt, parseExtInput, removeRule, setRuleMode } from './file-open-model'

describe('parseExtInput', () => {
  test('splits spaces, English/Chinese commas, Chinese ideographic comma, semicolons and deduplicates', () => {
    expect(parseExtInput(' .CSV, md，.PDF、tsv; csv ')).toEqual({
      exts: ['csv', 'md', 'pdf', 'tsv'],
      invalid: [],
    })
  })

  test('collects invalid tokens without dropping valid ones', () => {
    expect(parseExtInput('csv ..bad a/b 12345678901234567')).toEqual({
      exts: ['csv'],
      invalid: ['..bad', 'a/b', '12345678901234567'],
    })
  })
})

describe('addRules / setRuleMode / removeRule / filterRules', () => {
  test('adds new extensions and updates existing extension mode in place', () => {
    const base = [{ ext: 'xlsx', mode: 'system' as const }]
    const res = addRules(base, '.xlsx, csv', 'vscode')
    expect(res.error).toBeNull()
    expect(res.rules).toEqual([
      { ext: 'xlsx', mode: 'vscode' },
      { ext: 'csv', mode: 'vscode' },
    ])
  })

  test('rejects empty input, invalid ext, and protected ext set to system', () => {
    expect(addRules([], '   ', 'system').error).toBeTruthy()
    expect(addRules([], 'a/b', 'system').error).toContain('a/b')
    expect(addRules([], '.ps1', 'system').error).toContain('.ps1')
    expect(addRules([], 'exe', 'system').error).toContain('.exe')
    expect(isProtectedExt('BAT')).toBe(true)
    expect(isProtectedExt('xlsx')).toBe(false)
  })

  test('allows protected ext set to vscode, blocks switching it to system', () => {
    const added = addRules([], 'ps1', 'vscode')
    expect(added.error).toBeNull()
    expect(setRuleMode(added.rules, 'ps1', 'system').error).toContain('.ps1')
    expect(setRuleMode([{ ext: 'xlsx', mode: 'system' }], 'xlsx', 'vscode')).toEqual({
      rules: [{ ext: 'xlsx', mode: 'vscode' }],
      error: null,
    })
  })

  test('removes rule and filters ignoring leading dot and case', () => {
    const list = [
      { ext: 'xlsx', mode: 'system' as const },
      { ext: 'csv', mode: 'vscode' as const },
    ]
    expect(removeRule(list, 'xlsx')).toEqual([{ ext: 'csv', mode: 'vscode' }])
    expect(filterRules(list, '.XL')).toEqual([{ ext: 'xlsx', mode: 'system' }])
    expect(filterRules(list, '')).toEqual(list)
  })
})
