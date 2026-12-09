import { describe, expect, test } from 'vitest'
import { clampPercent, formatResetLabel, formatWindowLabel, usageTone } from './usage-model'

describe('usage-model', () => {
  test('clampPercent rounds and clamps fraction into 0..100', () => {
    expect(clampPercent(0.852)).toBe(85)
    expect(clampPercent(0.071)).toBe(7)
    expect(clampPercent(1)).toBe(100)
    expect(clampPercent(1.5)).toBe(100)
    expect(clampPercent(-0.2)).toBe(0)
    expect(clampPercent(Number.NaN)).toBe(0)
  })

  test('usageTone maps remaining percent to ok / warn / low', () => {
    expect(usageTone(85)).toBe('ok')
    expect(usageTone(50)).toBe('ok')
    expect(usageTone(49)).toBe('warn')
    expect(usageTone(20)).toBe('warn')
    expect(usageTone(19)).toBe('low')
    expect(usageTone(0)).toBe('low')
  })

  test('formatWindowLabel translates known windows and falls back cleanly', () => {
    expect(formatWindowLabel({ window: '5h', name: 'Five Hour Limit Remaining' })).toBe('5 小时额度')
    expect(formatWindowLabel({ window: 'weekly', name: 'Weekly Limit Remaining' })).toBe('每周额度')
    expect(formatWindowLabel({ window: 'daily', name: 'Daily Limit' })).toBe('Daily Limit')
  })

  test('formatResetLabel handles epoch-zero unused quota and future countdowns', () => {
    const now = Date.parse('2026-12-08T08:30:00Z')
    expect(formatResetLabel('1970-01-01T00:00:00Z', 1, now)).toBe('满额未消耗')
    expect(formatResetLabel('1970-01-01T00:00:00Z', 0.5, now)).toBe('待刷新')

    const inDays = formatResetLabel('2026-12-13T04:18:00Z', 0.85, now)
    expect(inDays).toContain('4天19小时后重置')

    const inHours = formatResetLabel('2026-12-08T12:04:00Z', 0.81, now)
    expect(inHours).toContain('3小时34分钟后重置')

    const inMins = formatResetLabel('2026-12-08T08:45:00Z', 0.4, now)
    expect(inMins).toContain('15分钟后重置')

    expect(formatResetLabel('2026-12-08T08:00:00Z', 0.2, now)).toBe('即将重置')
  })
})
