import type { TerminalMode } from './api'
import { SUPPORTED_IMAGE_MIMES } from './clipboard-paste'
import { formatDropped } from './drop-paths'

export const MAX_COMPOSER_ATTACHMENTS = 10

export type ComposerAttachment = {
  id: string
  winPath: string
  wslPath: string
  previewUrl: string
  name: string
  size: number
}

export type ComposerDraft = {
  text: string
  attachments: ComposerAttachment[]
}

export type DataTransferItemLike = {
  kind: string
  type: string
  getAsFile: () => Blob | null
}

export type DataTransferLike = {
  getData: (type: string) => string
  items?: ArrayLike<DataTransferItemLike> | null
}

export function canSubmitDraft(draft: ComposerDraft): boolean {
  return draft.text.trim().length > 0 || draft.attachments.length > 0
}

export function extractPasteEventImage(
  data: DataTransferLike | null | undefined,
): { mimeType: string; file: Blob } | null {
  if (!data) return null
  const text = data.getData('text/plain')
  if (text && text.length > 0) return null

  const items = data.items
  if (!items || items.length === 0) return null

  for (const mime of SUPPORTED_IMAGE_MIMES) {
    for (let i = 0; i < items.length; i++) {
      const item = items[i]
      if (item.kind === 'file' && item.type === mime) {
        const file = item.getAsFile()
        if (file) return { mimeType: mime, file }
      }
    }
  }
  return null
}

export function formatPlainComposerPayload(
  text: string,
  winPaths: string[],
  terminal: TerminalMode = 'wsl',
): string {
  const formattedPaths = winPaths.length > 0 ? formatDropped(winPaths, 'plain', terminal).trimEnd() : ''
  if (formattedPaths && text) return `${formattedPaths} ${text}`
  return formattedPaths || text
}
