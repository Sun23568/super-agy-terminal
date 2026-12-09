import type { IBufferRange, ILink } from '@xterm/xterm'
import { findCandidates, findWebUrls, parseValidWebUrl, type Candidate, type Cell, type WebUrlCandidate } from './link-detect'

export const LINK_CACHE_TTL_MS = 30_000
export const LINK_CACHE_MAX_ENTRIES = 128
export const LINK_WINDOW_RADIUS = 3

export type ResolvedCandidate = Candidate & {
  resolved: string
}

export type BufferLike = {
  readonly length: number
  getLine(y: number): { translateToString(trimRight?: boolean): string } | undefined
}

export type PaneLinksDeps = {
  paneId: string
  getBuffer: () => BufferLike
  getCols: () => number
  isDisposed: () => boolean
  resolvePaths: (paneId: string, candidates: string[]) => Promise<string[]>
  openInEditor: (path: string, line: number, col: number) => Promise<void>
  openExternalUrl?: (url: string) => Promise<void>
  onHoverLink?: (event: MouseEvent, resolved: string) => void
  onLeaveLink?: () => void
  onToast?: (msg: string) => void
  now?: () => number
}

/** Returns true only when the user holds Ctrl while clicking a terminal file link. */
export function isLinkOpenClick(event?: Pick<MouseEvent, 'ctrlKey'>): boolean {
  return Boolean(event?.ctrlKey)
}

const OSC_FILE_SCHEME_RE = /^file:\/\//i
const BARE_FILE_SCHEME_RE = /^file:\/\/\/?$/i
const OSC_HASH_LINE_RE = /^#L(\d+)(?::(\d+)|-L?\d+)?$/i
const OSC_COLON_LINE_RE = /:(\d+)(?::(\d+))?$/
const BARE_FILE_HOST_OR_DRIVE_RE = /^file:\/\/(?:\/?[A-Za-z]|[^/]*)$/i

function compareCells(a: Cell, b: Cell): number {
  return a.row !== b.row ? a.row - b.row : a.col - b.col
}

function rangesOverlap(a: Pick<Candidate, 'start' | 'end'>, b: Pick<Candidate, 'start' | 'end'>): boolean {
  return compareCells(a.start, b.end) <= 0 && compareCells(b.start, a.end) <= 0
}

/** Converts 0-based inclusive candidate cells (relative to startIdx) to xterm's 1-based inclusive buffer range. */
export function toBufferRange(c: Pick<Candidate, 'start' | 'end'>, startIdx: number): IBufferRange {
  return {
    start: { x: c.start.col + 1, y: startIdx + c.start.row + 1 },
    end: { x: c.end.col + 1, y: startIdx + c.end.row + 1 },
  }
}

/** Filters out shorter resolved candidates whose cells overlap or sit inside a longer resolved candidate. */
export function dedupeOverlapping(candidates: ResolvedCandidate[], cols: number): ResolvedCandidate[] {
  if (candidates.length <= 1) return candidates.slice()

  let maxCol = 0
  for (const c of candidates) {
    if (c.start.col > maxCol) maxCol = c.start.col
    if (c.end.col > maxCol) maxCol = c.end.col
  }
  const stride = Math.max(cols, maxCol + 1, 1)
  const spanOf = (c: Candidate): number =>
    c.end.row * stride + c.end.col - (c.start.row * stride + c.start.col) + 1

  const byPriority = candidates.slice().sort((a, b) => {
    const spanDiff = spanOf(b) - spanOf(a)
    if (spanDiff !== 0) return spanDiff
    const pathDiff = b.path.length - a.path.length
    if (pathDiff !== 0) return pathDiff
    const lineDiff = b.line - a.line
    if (lineDiff !== 0) return lineDiff
    return compareCells(a.start, b.start)
  })

  const accepted: ResolvedCandidate[] = []
  for (const cand of byPriority) {
    if (accepted.some((kept) => rangesOverlap(cand, kept))) continue
    accepted.push(cand)
  }
  accepted.sort((a, b) => compareCells(a.start, b.start))
  return accepted
}

/** Parses an OSC 8 URI, returning clean file:// path and optional 1-based line/col, or null for other schemes. */
export function parseOscFileUri(uri: string): { path: string; line: number; col: number } | null {
  if (!OSC_FILE_SCHEME_RE.test(uri) || BARE_FILE_SCHEME_RE.test(uri)) return null

  let pathPart = uri
  let line = 0
  let col = 0

  const hashIdx = uri.indexOf('#')
  if (hashIdx >= 0) {
    pathPart = uri.slice(0, hashIdx)
    const frag = uri.slice(hashIdx)
    const m = OSC_HASH_LINE_RE.exec(frag)
    if (m) {
      const parsedLine = Number(m[1])
      if (Number.isSafeInteger(parsedLine) && parsedLine > 0) {
        line = parsedLine
        if (m[2] !== undefined) {
          const parsedCol = Number(m[2])
          if (Number.isSafeInteger(parsedCol) && parsedCol > 0) {
            col = parsedCol
          }
        }
      }
    }
  } else if (uri.indexOf('?') < 0) {
    const m = OSC_COLON_LINE_RE.exec(uri)
    if (m && m.index > 0) {
      const candidateBase = uri.slice(0, m.index)
      const parsedLine = Number(m[1])
      if (
        Number.isSafeInteger(parsedLine) &&
        parsedLine > 0 &&
        !BARE_FILE_HOST_OR_DRIVE_RE.test(candidateBase)
      ) {
        pathPart = candidateBase
        line = parsedLine
        if (m[2] !== undefined) {
          const parsedCol = Number(m[2])
          if (Number.isSafeInteger(parsedCol) && parsedCol > 0) {
            col = parsedCol
          }
        }
      }
    }
  }

  if (!pathPart || BARE_FILE_SCHEME_RE.test(pathPart)) return null
  return { path: pathPart, line, col }
}

/** Reports whether an OSC 8 URI is supported for opening (either file:// or http(s)://). */
export function isOscLinkSupported(uri: string): boolean {
  return parseOscFileUri(uri) !== null || parseValidWebUrl(uri) !== null
}

type CachedLinkItem =
  | { kind: 'file'; start: Cell; end: Cell; candidate: ResolvedCandidate }
  | { kind: 'web'; start: Cell; end: Cell; candidate: WebUrlCandidate }

function dedupeCombined(files: ResolvedCandidate[], webs: WebUrlCandidate[], cols: number): CachedLinkItem[] {
  const dedupedFiles = dedupeOverlapping(files, cols)
  const combined: CachedLinkItem[] = [
    ...webs.map((candidate): CachedLinkItem => ({ kind: 'web', start: candidate.start, end: candidate.end, candidate })),
    ...dedupedFiles.map((candidate): CachedLinkItem => ({ kind: 'file', start: candidate.start, end: candidate.end, candidate })),
  ]
  if (combined.length <= 1) return combined

  let maxCol = 0
  for (const item of combined) {
    if (item.start.col > maxCol) maxCol = item.start.col
    if (item.end.col > maxCol) maxCol = item.end.col
  }
  const stride = Math.max(cols, maxCol + 1, 1)
  const spanOf = (item: CachedLinkItem): number =>
    item.end.row * stride + item.end.col - (item.start.row * stride + item.start.col) + 1

  const byPriority = combined.slice().sort((a, b) => {
    const spanDiff = spanOf(b) - spanOf(a)
    if (spanDiff !== 0) return spanDiff
    if (a.kind !== b.kind) return a.kind === 'web' ? -1 : 1
    return compareCells(a.start, b.start)
  })

  const accepted: CachedLinkItem[] = []
  for (const item of byPriority) {
    if (accepted.some((kept) => rangesOverlap(item, kept))) continue
    accepted.push(item)
  }
  accepted.sort((a, b) => compareCells(a.start, b.start))
  return accepted
}

type CacheEntry = {
  items: CachedLinkItem[]
  expiresAt: number
}

/** Creates per-pane terminal link provider and OSC 8 file:// + http(s):// handler with a 30s window cache. */
export function createPaneLinks(deps: PaneLinksDeps) {
  const now = deps.now ?? Date.now
  const cache = new Map<string, CacheEntry>()

  const storeCache = (key: string, items: CachedLinkItem[], ts: number) => {
    cache.delete(key)
    if (cache.size >= LINK_CACHE_MAX_ENTRIES) {
      for (const [k, v] of cache) {
        if (ts >= v.expiresAt) cache.delete(k)
      }
      while (cache.size >= LINK_CACHE_MAX_ENTRIES) {
        const oldest = cache.keys().next().value
        if (oldest === undefined) break
        cache.delete(oldest)
      }
    }
    cache.set(key, { items, expiresAt: ts + LINK_CACHE_TTL_MS })
  }

  const openResolved = async (resolved: string, line: number, col: number): Promise<void> => {
    if (deps.isDisposed()) return
    try {
      await deps.openInEditor(resolved, line, col)
    } catch (err) {
      if (!deps.isDisposed()) {
        const raw = err instanceof Error ? err.message : typeof err === 'string' ? err : ''
        const msg = raw.trim()
        deps.onToast?.(msg || '无法打开：' + resolved)
      }
    }
  }

  const openExternal = async (url: string): Promise<void> => {
    if (deps.isDisposed() || !deps.openExternalUrl) return
    try {
      await deps.openExternalUrl(url)
    } catch (err) {
      if (!deps.isDisposed()) {
        const raw = err instanceof Error ? err.message : typeof err === 'string' ? err : ''
        const msg = raw.trim()
        deps.onToast?.(msg || '无法打开：' + url)
      }
    }
  }

  const toLinks = (items: CachedLinkItem[], startIdx: number): ILink[] =>
    items.map((item) => {
      if (item.kind === 'web') {
        const url = item.candidate.url
        return {
          range: toBufferRange(item, startIdx),
          text: url,
          activate: (event) => {
            if (!isLinkOpenClick(event)) return
            void openExternal(url)
          },
          hover: (event) => {
            deps.onHoverLink?.(event, url)
          },
          leave: () => {
            deps.onLeaveLink?.()
          },
          dispose: () => {
            deps.onLeaveLink?.()
          },
        }
      }
      const c = item.candidate
      return {
        range: toBufferRange(c, startIdx),
        text: c.path,
        activate: (event) => {
          if (!isLinkOpenClick(event)) return
          void openResolved(c.resolved, c.line, c.col)
        },
        hover: (event) => {
          deps.onHoverLink?.(event, c.resolved)
        },
        leave: () => {
          deps.onLeaveLink?.()
        },
        dispose: () => {
          deps.onLeaveLink?.()
        },
      }
    })

  const provideLinks = (bufferLineNumber: number, cb: (links: ILink[] | undefined) => void): void => {
    if (deps.isDisposed()) {
      cb(undefined)
      return
    }
    const buf = deps.getBuffer()
    const bufIdx = bufferLineNumber - 1
    if (bufIdx < 0 || bufIdx >= buf.length) {
      cb(undefined)
      return
    }

    const startIdx = Math.max(0, bufIdx - LINK_WINDOW_RADIUS)
    const endIdx = Math.min(buf.length - 1, bufIdx + LINK_WINDOW_RADIUS)
    const lines: string[] = []
    for (let i = startIdx; i <= endIdx; i++) {
      lines.push(buf.getLine(i)?.translateToString(true) ?? '')
    }
    const row = bufIdx - startIdx
    const cols = deps.getCols()
    const cacheKey = `${row}:${cols}\n${lines.join('\n')}`
    const currentNow = now()

    const cached = cache.get(cacheKey)
    if (cached) {
      if (currentNow < cached.expiresAt) {
        cb(cached.items.length > 0 ? toLinks(cached.items, startIdx) : undefined)
        return
      }
      cache.delete(cacheKey)
    }

    const webUrls = findWebUrls(lines, row, cols)
    const candidates = findCandidates(lines, row, cols)
    if (candidates.length === 0) {
      const items = dedupeCombined([], webUrls, cols)
      storeCache(cacheKey, items, currentNow)
      cb(items.length > 0 ? toLinks(items, startIdx) : undefined)
      return
    }

    const uniquePaths = [...new Set(candidates.map((c) => c.path))]

    void (async () => {
      let resolvedPaths: string[]
      try {
        resolvedPaths = await deps.resolvePaths(deps.paneId, uniquePaths)
      } catch {
        const webOnly = dedupeCombined([], webUrls, cols)
        cb(webOnly.length > 0 ? toLinks(webOnly, startIdx) : undefined)
        return
      }
      if (deps.isDisposed()) {
        cb(undefined)
        return
      }

      const resolvedByPath = new Map<string, string>()
      for (let i = 0; i < uniquePaths.length; i++) {
        const winPath = Array.isArray(resolvedPaths) ? (resolvedPaths[i] ?? '') : ''
        if (winPath) {
          resolvedByPath.set(uniquePaths[i], winPath)
        }
      }

      const existing: ResolvedCandidate[] = []
      for (const c of candidates) {
        const resolved = resolvedByPath.get(c.path)
        if (resolved) {
          existing.push({ ...c, resolved })
        }
      }

      const items = dedupeCombined(existing, webUrls, cols)
      storeCache(cacheKey, items, now())
      cb(items.length > 0 ? toLinks(items, startIdx) : undefined)
    })()
  }

  const activateOscLink = async (uri: string, event?: Pick<MouseEvent, 'ctrlKey'>): Promise<void> => {
    if (deps.isDisposed() || !isLinkOpenClick(event)) return

    const webUrl = parseValidWebUrl(uri)
    if (webUrl) {
      await openExternal(webUrl)
      return
    }

    const parsed = parseOscFileUri(uri)
    if (!parsed) return

    let resolvedPaths: string[]
    try {
      resolvedPaths = await deps.resolvePaths(deps.paneId, [parsed.path])
    } catch {
      return
    }
    if (deps.isDisposed()) return

    const resolved = Array.isArray(resolvedPaths) ? (resolvedPaths[0] ?? '') : ''
    if (!resolved) return

    await openResolved(resolved, parsed.line, parsed.col)
  }

  const clear = () => {
    cache.clear()
  }

  return { provideLinks, activateOscLink, clear }
}
