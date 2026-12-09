export type ExitBannerState = {
  agyExited: boolean
  dismissed: boolean
}

export type ExitBannerView = {
  visible: boolean
  message: string
  buttonLabel: string
  disabled: boolean
}

export function initialExitBannerState(): ExitBannerState {
  return { agyExited: false, dismissed: false }
}

export function resetExitBanner(): ExitBannerState {
  return { agyExited: false, dismissed: false }
}

export function applyAgyState(prev: ExitBannerState, next: 'running' | 'exited'): ExitBannerState {
  if (next === 'running') {
    return { agyExited: false, dismissed: false }
  }
  return {
    agyExited: true,
    dismissed: prev.agyExited ? prev.dismissed : false,
  }
}

export function dismissExitBanner(prev: ExitBannerState): ExitBannerState {
  if (!prev.agyExited) return prev
  return { agyExited: true, dismissed: true }
}

export function exitBannerView(state: ExitBannerState, convId: string, resuming: boolean): ExitBannerView {
  return {
    visible: state.agyExited && !state.dismissed,
    message: convId.trim() ? '对话已退出' : 'agy 已退出',
    buttonLabel: resuming ? '正在重新进入…' : '重新进入对话 (Ctrl+Shift+R)',
    disabled: resuming,
  }
}
