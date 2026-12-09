import type { Mode } from './api'

/**
 * Number of upward and downward line-clearing passes sent to agy's terminal input box.
 * Empirically verified against Antigravity CLI:
 * - Ctrl+E (\x05) moves to end of current line, Ctrl+U (\x15) deletes to start of line,
 *   Backspace (\x7f) merges empty line upward;
 * - Delete (\x1b[3~) pulls the next line upward without exiting on empty prompt;
 * - Zero side effects on empty prompts or during active model streaming (no Ctrl+C, Esc, Ctrl+D, Ctrl+K).
 */
export const AGY_CLEAR_PASSES = 48

const AGY_CLEAR_SEQUENCE = '\x05\x15\x7f'.repeat(AGY_CLEAR_PASSES) + '\x1b[3~\x05\x15'.repeat(AGY_CLEAR_PASSES)

export type ClearInputTarget = {
  mode: Mode
  agyExited: boolean
  recordKey: (isEnter: boolean) => void
}

/** Returns the terminal byte sequence that safely clears the current input box for a pane. */
export function clearInputSequence(mode: Mode, agyExited: boolean): string {
  if (mode === 'plain' || agyExited) return '\x1b'
  return AGY_CLEAR_SEQUENCE
}

/** Clears the current terminal input box of pane id; returns false if the pane is gone. */
export async function clearPaneInput(
  views: { get(id: string): ClearInputTarget | undefined },
  writePane: (id: string, data: string) => Promise<void>,
  id: string,
): Promise<boolean> {
  const target = views.get(id)
  if (!target) return false
  target.recordKey(false)
  await writePane(id, clearInputSequence(target.mode, target.agyExited))
  return true
}
