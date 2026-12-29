import { describe, expect, test, vi } from 'vitest'
import {
  AGY_IMAGE_PASTE_SUFFIX,
  MAX_CLIPBOARD_IMAGE_BYTES,
  blobToBase64,
  formatClipboardImageForMode,
  pasteClipboardToPane,
  readClipboardContent,
} from './clipboard-paste'

function makeItem(map: Record<string, Blob>) {
  return {
    types: Object.keys(map),
    getType: async (t: string) => map[t],
  }
}

describe('readClipboardContent', () => {
  test('prefers non-empty text/plain over image when both exist (Excel/rich copy)', async () => {
    const res = await readClipboardContent({
      read: async () => [
        makeItem({
          'text/plain': new Blob(['A1\tB1'], { type: 'text/plain' }),
          'image/png': new Blob([new Uint8Array([1, 2, 3])], { type: 'image/png' }),
        }),
      ],
      readText: async () => '',
    })
    expect(res).toEqual({ kind: 'text', text: 'A1\tB1' })
  })

  test('picks image by MIME priority when text/plain is absent or empty', async () => {
    const png = new Blob([new Uint8Array([0x89, 0x50])], { type: 'image/png' })
    const jpg = new Blob([new Uint8Array([0xff, 0xd8])], { type: 'image/jpeg' })
    const res = await readClipboardContent({
      read: async () => [
        makeItem({
          'text/plain': new Blob([''], { type: 'text/plain' }),
          'image/jpeg': jpg,
          'image/png': png,
        }),
      ],
      readText: async () => '',
    })
    expect(res.kind).toBe('image')
    if (res.kind === 'image') {
      expect(res.mimeType).toBe('image/png')
      expect(res.blob).toBe(png)
    }
  })

  test('falls back to readText when clipboard.read throws', async () => {
    const res = await readClipboardContent({
      read: async () => {
        throw new Error('blocked')
      },
      readText: async () => 'fallback text',
    })
    expect(res).toEqual({ kind: 'text', text: 'fallback text' })
  })

  test('returns empty when clipboard has neither text nor supported image', async () => {
    const res = await readClipboardContent({
      read: async () => [makeItem({ 'text/html': new Blob(['<b>x</b>'], { type: 'text/html' }) })],
      readText: async () => '',
    })
    expect(res).toEqual({ kind: 'empty' })
  })
})

describe('blobToBase64 and formatClipboardImageForMode', () => {
  test('encodes binary blob without stack overflow', async () => {
    const bytes = new Uint8Array([0x89, 0x50, 0x4e, 0x47])
    expect(await blobToBase64(new Blob([bytes]))).toBe('iVBORw==')
  })

  test('formats WSL path for agy and quoted Windows path for plain cmd', () => {
    const saved = {
      winPath: 'C:\\Users\\Alice Smith\\AppData\\Local\\superTer\\clipboard\\clip-1.png',
      wslPath: '/mnt/c/Users/Alice Smith/AppData/Local/superTer/clipboard/clip-1.png',
      size: 100,
    }
    expect(formatClipboardImageForMode(saved, 'agy')).toBe(`'${saved.wslPath}'${AGY_IMAGE_PASTE_SUFFIX}`)
    expect(formatClipboardImageForMode(saved, 'plain')).toBe(`"${saved.winPath}" `)
    expect(formatClipboardImageForMode(saved, 'agy', 'powershell')).toBe(`"${saved.winPath}"`)
    expect(formatClipboardImageForMode(saved, 'plain', 'powershell')).toBe(`'${saved.winPath}' `)
  })
})

describe('pasteClipboardToPane', () => {
  test('saves image and pastes into original target pane even if focus changes mid-save', async () => {
    const pasteA = vi.fn()
    const pasteB = vi.fn()
    let focusedId = 'pane-a'
    const panes = new Map([
      ['pane-a', { mode: 'agy' as const, term: { paste: pasteA } }],
      ['pane-b', { mode: 'agy' as const, term: { paste: pasteB } }],
    ])
    const save = vi.fn(async () => {
      focusedId = 'pane-b'
      return { winPath: 'C:\\clip\\clip-1.png', wslPath: '/mnt/c/clip/clip-1.png', size: 4 }
    })
    const toast = vi.fn()
    await pasteClipboardToPane({
      targetId: focusedId,
      getPane: (id) => panes.get(id),
      clipboard: {
        read: async () => [makeItem({ 'image/png': new Blob([new Uint8Array([1, 2, 3, 4])]) })],
        readText: async () => '',
      },
      saveClipboardImage: save,
      toast,
    })
    expect(save).toHaveBeenCalledTimes(1)
    expect(pasteA).toHaveBeenCalledWith(`/mnt/c/clip/clip-1.png${AGY_IMAGE_PASTE_SUFFIX}`)
    expect(pasteB).not.toHaveBeenCalled()
    expect(toast).not.toHaveBeenCalled()
  })

  test('drops injection silently when target pane closes before save resolves', async () => {
    const panes = new Map([['pane-a', { mode: 'agy' as const, term: { paste: vi.fn() } }]])
    const save = vi.fn(async () => {
      panes.delete('pane-a')
      return { winPath: 'C:\\clip\\clip-1.png', wslPath: '/mnt/c/clip/clip-1.png', size: 4 }
    })
    const toast = vi.fn()
    await pasteClipboardToPane({
      targetId: 'pane-a',
      getPane: (id) => panes.get(id),
      clipboard: {
        read: async () => [makeItem({ 'image/png': new Blob([new Uint8Array([1, 2, 3, 4])]) })],
        readText: async () => '',
      },
      saveClipboardImage: save,
      toast,
    })
    expect(toast).not.toHaveBeenCalled()
  })

  test('rejects images larger than 20 MB before calling backend', async () => {
    const fakeLarge = { size: MAX_CLIPBOARD_IMAGE_BYTES + 1 } as Blob
    const save = vi.fn()
    const toast = vi.fn()
    await pasteClipboardToPane({
      targetId: 'pane-a',
      getPane: () => ({ mode: 'agy', term: { paste: vi.fn() } }),
      clipboard: {
        read: async () => [makeItem({ 'image/png': fakeLarge })],
        readText: async () => '',
      },
      saveClipboardImage: save,
      toast,
    })
    expect(save).not.toHaveBeenCalled()
    expect(toast).toHaveBeenCalledWith('图片超过 20 MB 上限，未粘贴')
  })

  test('shows toast when backend save rejects', async () => {
    const toast = vi.fn()
    await pasteClipboardToPane({
      targetId: 'pane-a',
      getPane: () => ({ mode: 'agy', term: { paste: vi.fn() } }),
      clipboard: {
        read: async () => [makeItem({ 'image/png': new Blob([new Uint8Array([1, 2])]) })],
        readText: async () => '',
      },
      saveClipboardImage: async () => {
        throw '磁盘空间不足'
      },
      toast,
    })
    expect(toast).toHaveBeenCalledWith('粘贴图片失败：磁盘空间不足')
  })
})
