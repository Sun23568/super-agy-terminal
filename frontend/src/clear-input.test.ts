import { describe, expect, test, vi } from 'vitest'
import { AGY_CLEAR_PASSES, clearInputSequence, clearPaneInput } from './clear-input'

describe('clearInputSequence', () => {
  test('uses Esc for plain cmd panes', () => {
    expect(clearInputSequence('plain', false)).toBe('\x1b')
  })

  test('uses Esc when an agy pane has exited back to cmd', () => {
    expect(clearInputSequence('agy', true)).toBe('\x1b')
  })

  test('uses side-effect-free multiline editing sequence for running agy panes', () => {
    const seq = clearInputSequence('agy', false)
    // Must contain repeated Ctrl+E + Ctrl+U + Backspace and Delete + Ctrl+E + Ctrl+U.
    expect(seq).toBe('\x05\x15\x7f'.repeat(AGY_CLEAR_PASSES) + '\x1b[3~\x05\x15'.repeat(AGY_CLEAR_PASSES))
    // Must never send Ctrl+C, Ctrl+D, Ctrl+K, or standalone Esc.
    expect(seq).not.toContain('\x03')
    expect(seq).not.toContain('\x04')
    expect(seq).not.toContain('\x0b')
    expect(seq.replaceAll('\x1b[3~', '')).not.toContain('\x1b')
  })
})

describe('clearPaneInput', () => {
  test('records non-enter key and writes clear sequence to backend', async () => {
    const recordKey = vi.fn()
    const writePane = vi.fn(async () => {})
    const views = new Map([['p1', { mode: 'agy' as const, agyExited: false, recordKey }]])

    const ok = await clearPaneInput(views, writePane, 'p1')
    expect(ok).toBe(true)
    expect(recordKey).toHaveBeenCalledWith(false)
    expect(writePane).toHaveBeenCalledWith('p1', clearInputSequence('agy', false))
  })

  test('returns false when pane does not exist', async () => {
    const writePane = vi.fn(async () => {})
    const ok = await clearPaneInput(new Map(), writePane, 'missing')
    expect(ok).toBe(false)
    expect(writePane).not.toHaveBeenCalled()
  })
})
