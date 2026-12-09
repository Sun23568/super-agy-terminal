import { describe, expect, test } from 'vitest'
import {
  applyAgyState,
  dismissExitBanner,
  exitBannerView,
  initialExitBannerState,
  resetExitBanner,
} from './exit-banner'

describe('exit-banner state machine', () => {
  test('starts hidden and shows banner when agy exits', () => {
    let s = initialExitBannerState()
    expect(exitBannerView(s, 'conv-1', false).visible).toBe(false)

    s = applyAgyState(s, 'exited')
    const view = exitBannerView(s, 'conv-1', false)
    expect(view.visible).toBe(true)
    expect(view.message).toBe('对话已退出')
    expect(view.buttonLabel).toBe('重新进入对话 (Ctrl+Shift+R)')
    expect(view.disabled).toBe(false)
  })

  test('shows fallback label when pane has no conversation ID yet', () => {
    const s = applyAgyState(initialExitBannerState(), 'exited')
    expect(exitBannerView(s, '', false).message).toBe('agy 已退出')
  })

  test('dismiss hides banner while keeping agyExited=true until next running->exited cycle', () => {
    let s = applyAgyState(initialExitBannerState(), 'exited')
    s = dismissExitBanner(s)
    expect(s.agyExited).toBe(true)
    expect(exitBannerView(s, 'conv-1', false).visible).toBe(false)

    // Repeated exited event in same cycle keeps banner dismissed.
    s = applyAgyState(s, 'exited')
    expect(exitBannerView(s, 'conv-1', false).visible).toBe(false)

    // Running clears dismissed, so a future exit shows banner again.
    s = applyAgyState(s, 'running')
    expect(s.agyExited).toBe(false)
    s = applyAgyState(s, 'exited')
    expect(exitBannerView(s, 'conv-1', false).visible).toBe(true)
  })

  test('reset clears exited state and busy state disables button', () => {
    const s = applyAgyState(initialExitBannerState(), 'exited')
    expect(exitBannerView(s, 'conv-1', true)).toMatchObject({
      visible: true,
      buttonLabel: '正在重新进入…',
      disabled: true,
    })
    const cleared = resetExitBanner()
    expect(cleared).toEqual({ agyExited: false, dismissed: false })
  })
})
