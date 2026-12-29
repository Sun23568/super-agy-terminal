import type { Mode, TerminalMode } from './api'
import { formatAgyImagePath, formatClipboardImageForMode } from './clipboard-paste'
import { formatPlainComposerPayload } from './composer-model'

export const SUBMIT_DELAY = 50
export const IMAGE_PASTE_GAP = 80

export type SendTarget = {
  term: { paste: (text: string) => void }
  recordKey: (isEnter: boolean) => void
}

export type ComposerImagePath = {
  winPath: string
  wslPath: string
}

/**
 * Pastes text into a pane; with submit, records Enter and sends '\r' SUBMIT_DELAY ms later.
 * Resolves false when the pane is gone; rejects when writePane fails.
 */
export async function sendPaneText(
  views: { get(id: string): SendTarget | undefined },
  writePane: (id: string, data: string) => Promise<void>,
  id: string,
  text: string,
  submit: boolean,
): Promise<boolean> {
  const v = views.get(id)
  if (!v) return false
  v.term.paste(text)
  if (submit) {
    await new Promise<void>((r) => setTimeout(r, SUBMIT_DELAY))
    const target = views.get(id)
    if (!target) return false
    target.recordKey(true)
    await writePane(id, '\r')
  }
  return true
}

/**
 * Sends a multi-line composer message (text and/or saved clipboard image attachments)
 * and submits with '\r'.
 * For agy panes, pastes each WSL image path separately so agy attaches every image,
 * then pastes optional text and sends Enter.
 * For plain cmd panes, combines formatted Windows paths with optional text.
 */
export async function sendPaneComposerMessage(
  views: { get(id: string): SendTarget | undefined },
  writePane: (id: string, data: string) => Promise<void>,
  id: string,
  mode: Mode,
  text: string,
  attachments: ComposerImagePath[],
  terminal: TerminalMode = 'wsl',
): Promise<boolean> {
  if (attachments.length === 0) {
    return sendPaneText(views, writePane, id, text, true)
  }

  if (mode === 'plain') {
    const payload = formatPlainComposerPayload(
      text,
      attachments.map((a) => a.winPath),
      terminal,
    )
    return sendPaneText(views, writePane, id, payload, true)
  }

  for (let i = 0; i < attachments.length; i++) {
    const target = views.get(id)
    if (!target) return false
    const formatted =
      terminal === 'wsl'
        ? formatAgyImagePath(attachments[i].wslPath)
        : formatClipboardImageForMode(
            { winPath: attachments[i].winPath, wslPath: attachments[i].wslPath, size: 0 },
            'agy',
            terminal,
          )
    target.term.paste(formatted)
    const hasMore = i < attachments.length - 1 || text.length > 0
    if (hasMore) {
      await new Promise<void>((r) => setTimeout(r, IMAGE_PASTE_GAP))
    }
  }

  if (text.length > 0) {
    const target = views.get(id)
    if (!target) return false
    target.term.paste(text)
  }

  await new Promise<void>((r) => setTimeout(r, SUBMIT_DELAY))
  const finalTarget = views.get(id)
  if (!finalTarget) return false
  finalTarget.recordKey(true)
  await writePane(id, '\r')
  return true
}
