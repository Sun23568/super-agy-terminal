export type Action =
  | 'tasks'
  | 'nextPending'
  | 'balance'
  | 'undoClose'
  | 'splitRight'
  | 'splitDown'
  | 'newPlain'
  | 'openDir'
  | 'close'
  | 'zoom'
  | 'history'
  | 'focusLeft'
  | 'focusRight'
  | 'focusUp'
  | 'focusDown'
  | 'copy'
  | 'paste'
  | 'palette'
  | 'composer'
  | 'openSettings'
  | 'usage'
  | 'cyclePermission'
  | 'clearInput'
  | 'changeDir'
  | 'resumePane'
  | 'fontUp'
  | 'fontDown'
  | 'fontReset'

/** Returns true when a global action is allowed to run while a modal dialog is open. */
export function isModalAllowedAction(a: Action): boolean {
  return a === 'openDir' || a === 'changeDir' || a === 'history'
}

/** Maps a keyboard event to an app action; all app shortcuts use Ctrl+Shift. */
export function actionFor(e: KeyboardEvent): Action | null {
  if (!e.ctrlKey || !e.shiftKey || e.altKey || e.metaKey) return null
  switch (e.code) {
    case 'KeyB': return 'tasks'
    case 'KeyJ': return 'nextPending'
    case 'KeyL': return 'balance'
    case 'KeyT': return 'undoClose'
    case 'KeyD': return 'splitRight'
    case 'KeyE': return 'splitDown'
    case 'KeyN': return 'newPlain'
    case 'KeyO': return 'openDir'
    case 'KeyW': return 'close'
    case 'Enter': return 'zoom'
    case 'KeyH': return 'history'
    case 'ArrowLeft': return 'focusLeft'
    case 'ArrowRight': return 'focusRight'
    case 'ArrowUp': return 'focusUp'
    case 'ArrowDown': return 'focusDown'
    case 'KeyC': return 'copy'
    case 'KeyV': return 'paste'
    case 'KeyP': return 'palette'
    case 'KeyI': return 'composer'
    case 'Comma': return 'openSettings'
    case 'Backspace': return 'clearInput'
    case 'KeyG': return 'changeDir'
    case 'KeyR': return 'resumePane'
    case 'KeyU': return 'usage'
    case 'KeyM': return 'cyclePermission'
    case 'Equal':
    case 'NumpadAdd': return 'fontUp'
    case 'Minus':
    case 'NumpadSubtract': return 'fontDown'
    case 'Digit0':
    case 'Numpad0': return 'fontReset'
  }
  return null
}

export function bindKeys(handler: (a: Action) => void) {
  window.addEventListener(
    'keydown',
    (e) => {
      const a = actionFor(e)
      if (!a) return
      // Let real text inputs (rename box, history search, dir picker) keep their own editing shortcuts.
      const t = e.target as HTMLElement | null
      const inInput = !!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA') && !t.classList.contains('xterm-helper-textarea')
      if (inInput && (a === 'copy' || a === 'paste' || a === 'close' || a.startsWith('focus'))) return
      if (inInput && a === 'clearInput' && !t.classList.contains('composer-input')) return
      e.preventDefault()
      e.stopPropagation()
      handler(a)
    },
    true,
  )
}
