import { describe, expect, test } from 'vitest'
import { FONT_DEFAULT, FONT_MAX, FONT_MIN, WHEEL_STEP, accumulateWheel, clampFont, wheelDeltaPx } from './font'

describe('font constants', () => {
  test('match spec values', () => {
    expect(FONT_MIN).toBe(8)
    expect(FONT_MAX).toBe(32)
    expect(FONT_DEFAULT).toBe(14)
    expect(WHEEL_STEP).toBe(100)
  })
})

describe('clampFont', () => {
  test('clamps below min and above max', () => {
    expect(clampFont(7)).toBe(8)
    expect(clampFont(40)).toBe(32)
    expect(clampFont(8)).toBe(8)
    expect(clampFont(32)).toBe(32)
    expect(clampFont(14)).toBe(14)
  })
})

describe('accumulateWheel', () => {
  test('handles single and multi-step wheel deltas', () => {
    expect(accumulateWheel(0, -100)).toEqual({ acc: 0, steps: 1 })
    expect(accumulateWheel(0, -30)).toEqual({ acc: -30, steps: 0 })
    expect(accumulateWheel(-80, -30)).toEqual({ acc: -10, steps: 1 })
    expect(accumulateWheel(0, 250)).toEqual({ acc: 50, steps: -2 })
  })

  test('avoids -0 and resets partial accumulator on direction reversal', () => {
    expect(accumulateWheel(0, 0)).toEqual({ acc: 0, steps: 0 })
    expect(accumulateWheel(0, 30)).toEqual({ acc: 30, steps: 0 })
    expect(accumulateWheel(-30, 40)).toEqual({ acc: 40, steps: 0 })
    expect(accumulateWheel(80, -100)).toEqual({ acc: 0, steps: 1 })
  })
})

describe('wheelDeltaPx', () => {
  test('normalizes pixel, line, and page delta modes', () => {
    expect(wheelDeltaPx(-100, 0)).toBe(-100)
    expect(wheelDeltaPx(-3, 1)).toBe(-102)
    expect(wheelDeltaPx(1, 2)).toBe(WHEEL_STEP)
  })
})
