import { describe, expect, test } from 'vitest'
import { actionFor, isModalAllowedAction, type Action } from './keys'

describe('isModalAllowedAction', () => {
  test.each<Action>(['openDir', 'history'])(
    'returns true for %s when modal is open',
    (action) => {
      expect(isModalAllowedAction(action)).toBe(true)
    },
  )

  test.each<Action>([
    'splitRight',
    'splitDown',
    'newPlain',
    'close',
    'zoom',
    'copy',
    'paste',
    'focusLeft',
    'focusRight',
    'focusUp',
    'focusDown',
    'palette',
    'composer',
    'openSettings',
    'fontUp',
    'fontDown',
    'fontReset',
  ])('returns false for %s when modal is open', (action) => {
    expect(isModalAllowedAction(action)).toBe(false)
  })
})

function key(code: string): KeyboardEvent {
  return { ctrlKey: true, shiftKey: true, altKey: false, metaKey: false, code } as KeyboardEvent
}

describe('actionFor new shortcuts', () => {
  test.each<[string, Action]>([
    ['KeyP', 'palette'],
    ['KeyI', 'composer'],
    ['Comma', 'openSettings'],
    ['Equal', 'fontUp'],
    ['NumpadAdd', 'fontUp'],
    ['Minus', 'fontDown'],
    ['NumpadSubtract', 'fontDown'],
    ['Digit0', 'fontReset'],
    ['Numpad0', 'fontReset'],
  ])('Ctrl+Shift+%s maps to %s', (code, action) => {
    expect(actionFor(key(code))).toBe(action)
  })

  test('requires Ctrl+Shift', () => {
    expect(actionFor({ ...key('KeyP'), shiftKey: false } as KeyboardEvent)).toBeNull()
  })
})
