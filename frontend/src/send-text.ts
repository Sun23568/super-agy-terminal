export const SUBMIT_DELAY = 50

export type SendTarget = {
  term: { paste: (text: string) => void }
  recordKey: (isEnter: boolean) => void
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
