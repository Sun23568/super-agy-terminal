import { describe, expect, test } from 'vitest'
import {
  MAX_COMPOSER_ATTACHMENTS,
  canSubmitDraft,
  extractPasteEventImage,
  formatPlainComposerPayload,
  type ComposerAttachment,
} from './composer-model'

function makeAtt(id: string): ComposerAttachment {
  return {
    id,
    winPath: `C:\\clip\\${id}.png`,
    wslPath: `/mnt/c/clip/${id}.png`,
    previewUrl: `blob:${id}`,
    name: `${id}.png`,
    size: 128,
  }
}

describe('composer-model', () => {
  test('canSubmitDraft allows text-only, image-only, or both, and rejects empty', () => {
    expect(canSubmitDraft({ text: '', attachments: [] })).toBe(false)
    expect(canSubmitDraft({ text: '   \n\t ', attachments: [] })).toBe(false)
    expect(canSubmitDraft({ text: '', attachments: [makeAtt('a1')] })).toBe(true)
    expect(canSubmitDraft({ text: '   ', attachments: [makeAtt('a1')] })).toBe(true)
    expect(canSubmitDraft({ text: 'hello', attachments: [] })).toBe(true)
  })

  test('extractPasteEventImage returns null when non-empty text/plain exists', () => {
    const png = new Blob([new Uint8Array([1, 2, 3])], { type: 'image/png' })
    const res = extractPasteEventImage({
      getData: (t) => (t === 'text/plain' ? 'col1\tcol2' : ''),
      items: [{ kind: 'file', type: 'image/png', getAsFile: () => png }],
    })
    expect(res).toBeNull()
  })

  test('extractPasteEventImage selects image by MIME priority when text/plain is empty', () => {
    const jpg = new Blob([new Uint8Array([0xff, 0xd8])], { type: 'image/jpeg' })
    const png = new Blob([new Uint8Array([0x89, 0x50])], { type: 'image/png' })
    const res = extractPasteEventImage({
      getData: () => '',
      items: [
        { kind: 'string', type: 'text/html', getAsFile: () => null },
        { kind: 'file', type: 'image/jpeg', getAsFile: () => jpg },
        { kind: 'file', type: 'image/png', getAsFile: () => png },
      ],
    })
    expect(res).toEqual({ mimeType: 'image/png', file: png })
  })

  test('extractPasteEventImage returns null when no supported image item exists', () => {
    const res = extractPasteEventImage({
      getData: () => '',
      items: [{ kind: 'file', type: 'application/pdf', getAsFile: () => new Blob(['pdf']) }],
    })
    expect(res).toBeNull()
    expect(extractPasteEventImage(null)).toBeNull()
  })

  test('formatPlainComposerPayload formats paths and optional text cleanly', () => {
    expect(MAX_COMPOSER_ATTACHMENTS).toBe(10)
    expect(formatPlainComposerPayload('', ['C:\\clip\\a.png', 'C:\\My Dir\\b.png'])).toBe(
      'C:\\clip\\a.png "C:\\My Dir\\b.png"',
    )
    expect(formatPlainComposerPayload('check this', ['C:\\clip\\a.png'])).toBe('C:\\clip\\a.png check this')
    expect(formatPlainComposerPayload('only text', [])).toBe('only text')
  })
})
