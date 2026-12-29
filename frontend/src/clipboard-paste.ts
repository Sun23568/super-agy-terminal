import type { Mode, SavedClipboardImage, TerminalMode } from './api'
import { formatDropped } from './drop-paths'

export const MAX_CLIPBOARD_IMAGE_BYTES = 20 * 1024 * 1024

export const SUPPORTED_IMAGE_MIMES = [
  'image/png',
  'image/jpeg',
  'image/webp',
  'image/gif',
  'image/bmp',
] as const

export const AGY_IMAGE_PASTE_SUFFIX = ''

const SAFE_POSIX_PATH_RE = /^[A-Za-z0-9/._\-~+@:]+$/

export type ClipboardItemLike = {
  types: readonly string[]
  getType: (type: string) => Promise<Blob>
}

export type ClipboardLike = {
  read?: () => Promise<ClipboardItemLike[]>
  readText: () => Promise<string>
}

export type ClipboardReadResult =
  | { kind: 'text'; text: string }
  | { kind: 'image'; mimeType: string; blob: Blob }
  | { kind: 'empty' }

export type PastePaneTarget = {
  mode: Mode
  terminal?: TerminalMode
  term: { paste: (text: string) => void }
}

export type PasteToPaneOptions = {
  targetId: string | null
  getPane: (id: string) => PastePaneTarget | undefined
  clipboard: ClipboardLike
  saveClipboardImage: (mimeType: string, dataBase64: string) => Promise<SavedClipboardImage>
  toast: (msg: string, kind?: 'error' | 'info') => void
}

function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err)
}

function quotePosix(path: string): string {
  if (SAFE_POSIX_PATH_RE.test(path)) return path
  return `'${path.replace(/'/g, "'\\''")}'`
}

export function formatAgyImagePath(wslPath: string): string {
  return `${quotePosix(wslPath)}${AGY_IMAGE_PASTE_SUFFIX}`
}

export function formatClipboardImageForMode(
  saved: SavedClipboardImage,
  mode: Mode,
  terminal: TerminalMode = 'wsl',
): string {
  if (terminal === 'powershell') {
    if (mode === 'agy') return formatDropped([saved.winPath], 'agy', 'powershell').trimEnd()
    return formatDropped([saved.winPath], 'plain', 'powershell')
  }
  if (terminal === 'macos') {
    return `${quotePosix(saved.winPath)}${mode === 'agy' ? AGY_IMAGE_PASTE_SUFFIX : ' '}`
  }
  if (mode === 'agy') return formatAgyImagePath(saved.wslPath)
  return formatDropped([saved.winPath], 'plain', 'wsl')
}

export async function blobToBase64(blob: Blob): Promise<string> {
  const bytes = new Uint8Array(await blob.arrayBuffer())
  const chunkSize = 8192
  let binary = ''
  for (let i = 0; i < bytes.length; i += chunkSize) {
    const slice = bytes.subarray(i, Math.min(i + chunkSize, bytes.length))
    binary += String.fromCharCode(...slice)
  }
  return btoa(binary)
}

export async function readClipboardContent(clipboard: ClipboardLike): Promise<ClipboardReadResult> {
  if (clipboard.read) {
    try {
      const items = await clipboard.read()
      for (const item of items) {
        if (item.types.includes('text/plain')) {
          const textBlob = await item.getType('text/plain')
          const text = await textBlob.text()
          if (text.length > 0) return { kind: 'text', text }
        }
      }
      for (const mime of SUPPORTED_IMAGE_MIMES) {
        for (const item of items) {
          if (item.types.includes(mime)) {
            const blob = await item.getType(mime)
            return { kind: 'image', mimeType: mime, blob }
          }
        }
      }
      return { kind: 'empty' }
    } catch (readErr) {
      const text = await clipboard.readText().catch(() => {
        throw readErr
      })
      if (text.length > 0) return { kind: 'text', text }
      throw readErr
    }
  }

  const text = await clipboard.readText()
  if (text.length > 0) return { kind: 'text', text }
  return { kind: 'empty' }
}

export async function pasteClipboardToPane(opts: PasteToPaneOptions): Promise<void> {
  const targetId = opts.targetId
  if (!targetId || !opts.getPane(targetId)) return

  let content: ClipboardReadResult
  try {
    content = await readClipboardContent(opts.clipboard)
  } catch (err) {
    opts.toast(`无法读取剪贴板内容：${errorMessage(err)}`)
    return
  }

  if (content.kind === 'empty') return

  if (content.kind === 'text') {
    opts.getPane(targetId)?.term.paste(content.text)
    return
  }

  if (content.blob.size <= 0) return
  if (content.blob.size > MAX_CLIPBOARD_IMAGE_BYTES) {
    opts.toast('图片超过 20 MB 上限，未粘贴')
    return
  }

  let saved: SavedClipboardImage
  try {
    const b64 = await blobToBase64(content.blob)
    saved = await opts.saveClipboardImage(content.mimeType, b64)
  } catch (err) {
    opts.toast(`粘贴图片失败：${errorMessage(err)}`)
    return
  }

  const target = opts.getPane(targetId)
  if (!target) return
  target.term.paste(formatClipboardImageForMode(saved, target.mode, target.terminal ?? 'wsl'))
}
