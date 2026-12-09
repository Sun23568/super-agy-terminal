export type Cell = { row: number; col: number }
export type Candidate = { path: string; line: number; col: number; start: Cell; end: Cell }
export type WebUrlCandidate = { url: string; start: Cell; end: Cell }

const WIDE_CHAR_RE =
  /[\u1100-\u115F\u2E80-\uA4CF\uAC00-\uD7A3\uF900-\uFAFF\uFE30-\uFE4F\uFF00-\uFF60\uFFE0-\uFFE6]/
const STD_BOUNDARY_RE = /[\s、，。；：（）「」【】,()[\]<>"'`\u2500-\u257F]/
const SPAN_HARD_STOP_RE = /[、，。；：（）「」【】,;<>"'`\u2500-\u257F]/
const BORDER_OR_WS_CHAR_RE = /[\s\u2500-\u257F]/
const TRAILING_BORDER_OR_WS_RE = /^[\s\u2500-\u257F]*$/
const QUOTE_CHARS = new Set(['"', "'", '`'])
const ROOT_SPAN_START_RE =
  /(?:[Ff][Ii][Ll][Ee]:\/\/(?:\/[A-Za-z]:[\\/]|\/mnt\/[A-Za-z](?:\/|$))|[A-Za-z]:[\\/]|\/mnt\/[A-Za-z](?:\/|$))/g
const HASH_LINE_RE = /#L(\d+)(?:-L?\d+)?$/
const COLON_LINE_RE = /:(\d+)(?::(\d+))?$/
const NON_FILE_SCHEME_RE = /^(?!file:\/\/)[a-z][a-z0-9+.-]*:\/\//i
const NAME_EXT_EXT_RE = /^[A-Za-z0-9]{1,8}$/
const DIGITS_OR_DOTS_RE = /^[\d.]+$/
const WEB_URL_START_RE = /https?:\/\//gi
const WEB_URL_STOP_RE = /[\s<>"'`、，。；：！？「」【】（）\u2500-\u257F]/
const WEB_URL_ALWAYS_TRIM_TAIL = new Set(['.', ',', ';', ':', '!', '?', "'", '"', '`'])
const BOX_BORDER_RE = /[\u2500-\u257F]/

type Span = { start: number; end: number }

type ParsedPath = {
  path: string
  line: number
  col: number
  strippedTailChars: number
}

function buildColMap(line: string): number[] {
  const map = new Array<number>(line.length + 1)
  let col = 0
  let i = 0
  for (const ch of line) {
    const w = WIDE_CHAR_RE.test(ch) ? 2 : 1
    for (let k = 0; k < ch.length; k++) {
      map[i + k] = col
    }
    col += w
    i += ch.length
  }
  map[line.length] = col
  return map
}

function isValidPath(p: string, allowSpacesInNameExt: boolean): boolean {
  if (!p) return false
  if (/^https?:\/\//i.test(p) || NON_FILE_SCHEME_RE.test(p)) return false
  if (/^file:\/\/\/?$/i.test(p)) return false
  if (/^[\\/]+$/.test(p)) return false

  if (p.startsWith('./') || p.startsWith('../') || p.includes('/') || p.includes('\\')) {
    return true
  }

  if (p.includes(':')) return false
  if (!allowSpacesInNameExt && /\s/.test(p)) return false

  const dot = p.lastIndexOf('.')
  if (dot <= 0 || dot === p.length - 1) return false
  const name = p.slice(0, dot)
  const ext = p.slice(dot + 1)
  if (name.endsWith('.')) return false
  if (!NAME_EXT_EXT_RE.test(ext)) return false
  if (DIGITS_OR_DOTS_RE.test(name)) return false
  return true
}

function parseRawPath(raw: string, allowSpacesInNameExt: boolean): ParsedPath | null {
  let end = raw.length
  while (end > 0 && (raw[end - 1] === '.' || raw[end - 1] === ':')) {
    end--
  }
  if (end === 0) return null

  const strippedTailChars = raw.length - end
  const trimmed = raw.slice(0, end)
  if (/^https?:\/\//i.test(trimmed) || NON_FILE_SCHEME_RE.test(trimmed)) {
    return null
  }

  let pathPart = trimmed
  let line = 0
  let col = 0

  const hashMatch = HASH_LINE_RE.exec(trimmed)
  if (hashMatch && hashMatch.index > 0) {
    const parsedLine = Number(hashMatch[1])
    if (Number.isSafeInteger(parsedLine) && parsedLine > 0) {
      pathPart = trimmed.slice(0, hashMatch.index)
      line = parsedLine
    }
  } else {
    const colonMatch = COLON_LINE_RE.exec(trimmed)
    if (colonMatch && colonMatch.index > 0) {
      const candidateBase = trimmed.slice(0, colonMatch.index)
      const parsedLine = Number(colonMatch[1])
      if (
        Number.isSafeInteger(parsedLine) &&
        parsedLine > 0 &&
        !/^[A-Za-z]$/.test(candidateBase) &&
        !/^file:\/\/\/?$/i.test(candidateBase)
      ) {
        pathPart = candidateBase
        line = parsedLine
        if (colonMatch[2] !== undefined) {
          const parsedCol = Number(colonMatch[2])
          if (Number.isSafeInteger(parsedCol) && parsedCol > 0) {
            col = parsedCol
          }
        }
      }
    }
  }

  if (!isValidPath(pathPart, allowSpacesInNameExt)) return null
  return { path: pathPart, line, col, strippedTailChars }
}

function buildCandidate(
  raw: string,
  startRow: number,
  startIdx: number,
  endRow: number,
  lastSegStartIdx: number,
  lastSegEndIdx: number,
  colMaps: number[][],
  allowSpacesInNameExt: boolean,
): Candidate | null {
  const parsed = parseRawPath(raw, allowSpacesInNameExt)
  if (!parsed) return null

  const adjustedLastEnd = lastSegEndIdx - parsed.strippedTailChars
  if (adjustedLastEnd <= lastSegStartIdx) return null

  return {
    path: parsed.path,
    line: parsed.line,
    col: parsed.col,
    start: {
      row: startRow,
      col: colMaps[startRow][startIdx],
    },
    end: {
      row: endRow,
      col: colMaps[endRow][adjustedLastEnd] - 1,
    },
  }
}

function scanStdTokens(line: string): Span[] {
  const out: Span[] = []
  let i = 0
  while (i < line.length) {
    while (i < line.length && STD_BOUNDARY_RE.test(line[i])) i++
    if (i >= line.length) break
    const start = i
    while (i < line.length && !STD_BOUNDARY_RE.test(line[i])) i++
    out.push({ start, end: i })
  }
  return out
}

function firstContinuationToken(line: string): Span | null {
  let i = 0
  while (i < line.length && BORDER_OR_WS_CHAR_RE.test(line[i])) i++
  if (i >= line.length || STD_BOUNDARY_RE.test(line[i])) return null
  const start = i
  while (i < line.length && !STD_BOUNDARY_RE.test(line[i])) i++
  return { start, end: i }
}

function reachesLineEnd(line: string, rawEnd: number, colMap: number[], cols: number): boolean {
  const rest = line.slice(rawEnd)
  if (TRAILING_BORDER_OR_WS_RE.test(rest)) return true
  return cols > 0 && rawEnd === line.length && colMap[line.length] >= cols - 1
}

function collectQuotedCandidates(
  line: string,
  row: number,
  colMaps: number[][],
  push: (c: Candidate | null) => void,
): void {
  let i = 0
  while (i < line.length) {
    const q = line[i]
    if (!QUOTE_CHARS.has(q)) {
      i++
      continue
    }
    if (q === "'" && i > 0 && /[A-Za-z0-9]/.test(line[i - 1])) {
      i++
      continue
    }
    const closeIdx = line.indexOf(q, i + 1)
    if (closeIdx < 0) {
      i++
      continue
    }
    let s = i + 1
    let e = closeIdx
    while (s < e && /\s/.test(line[s])) s++
    while (e > s && /\s/.test(line[e - 1])) e--
    if (e > s) {
      const inner = line.slice(s, e)
      if (!/[、，。；：「」【】\u2500-\u257F]/.test(inner)) {
        push(buildCandidate(inner, row, s, row, s, e, colMaps, true))
      }
    }
    i = closeIdx + 1
  }
}

function collectDriveAndMntSpans(
  line: string,
  row: number,
  colMaps: number[][],
  push: (c: Candidate | null) => void,
): void {
  ROOT_SPAN_START_RE.lastIndex = 0
  let match: RegExpExecArray | null
  while ((match = ROOT_SPAN_START_RE.exec(line)) !== null) {
    const start = match.index
    if (start > 0 && !STD_BOUNDARY_RE.test(line[start - 1])) {
      continue
    }
    let end = start
    let parenDepth = 0
    let bracketDepth = 0
    while (end < line.length) {
      const ch = line[end]
      if (SPAN_HARD_STOP_RE.test(ch)) break
      if (ch === '(') {
        parenDepth++
      } else if (ch === ')') {
        if (parenDepth === 0) break
        parenDepth--
      } else if (ch === '[') {
        bracketDepth++
      } else if (ch === ']') {
        if (bracketDepth === 0) break
        bracketDepth--
      }
      end++
    }
    while (end > start && /\s/.test(line[end - 1])) {
      end--
    }
    if (end > start) {
      push(buildCandidate(line.slice(start, end), row, start, row, start, end, colMaps, true))
    }
  }
}

/** Finds all file/directory link candidates in `lines` whose cell range covers `row`. */
export function findCandidates(lines: string[], row: number, cols: number): Candidate[] {
  if (row < 0 || row >= lines.length) return []

  const colMaps = lines.map(buildColMap)
  const out: Candidate[] = []
  const seen = new Set<string>()

  const push = (cand: Candidate | null) => {
    if (!cand) return
    if (cand.start.row > row || cand.end.row < row) return
    const key = `${cand.path}\0${cand.line}\0${cand.col}\0${cand.start.row}\0${cand.start.col}\0${cand.end.row}\0${cand.end.col}`
    if (seen.has(key)) return
    seen.add(key)
    out.push(cand)
  }

  const firstStartRow = Math.max(0, row - 2)
  for (let r = firstStartRow; r <= row; r++) {
    const line0 = lines[r]
    const tokens = scanStdTokens(line0)
    for (const seg0 of tokens) {
      const raw0 = line0.slice(seg0.start, seg0.end)
      if (r === row) {
        push(buildCandidate(raw0, r, seg0.start, r, seg0.start, seg0.end, colMaps, false))
      }

      if (!reachesLineEnd(line0, seg0.end, colMaps[r], cols) || r + 1 >= lines.length) {
        continue
      }

      const line1 = lines[r + 1]
      const seg1 = firstContinuationToken(line1)
      if (!seg1) continue

      const raw1 = raw0 + line1.slice(seg1.start, seg1.end)
      push(buildCandidate(raw1, r, seg0.start, r + 1, seg1.start, seg1.end, colMaps, false))

      if (!reachesLineEnd(line1, seg1.end, colMaps[r + 1], cols) || r + 2 >= lines.length) {
        continue
      }

      const line2 = lines[r + 2]
      const seg2 = firstContinuationToken(line2)
      if (!seg2) continue

      const raw2 = raw1 + line2.slice(seg2.start, seg2.end)
      push(buildCandidate(raw2, r, seg0.start, r + 2, seg2.start, seg2.end, colMaps, false))
    }
  }

  collectQuotedCandidates(lines[row], row, colMaps, push)
  collectDriveAndMntSpans(lines[row], row, colMaps, push)

  return out
}

/** Validates raw text as an http:// or https:// URL with a non-empty host. */
export function parseValidWebUrl(raw: string): string | null {
  const trimmed = raw.trim()
  if (!/^https?:\/\//i.test(trimmed)) return null
  for (let i = 0; i < trimmed.length; i++) {
    const code = trimmed.charCodeAt(i)
    if (code < 0x20 || code === 0x7f) return null
  }
  try {
    const u = new URL(trimmed)
    if ((u.protocol !== 'http:' && u.protocol !== 'https:') || !u.hostname) return null
    return trimmed
  } catch {
    return null
  }
}

function countChar(s: string, ch: string): number {
  let n = 0
  for (let i = 0; i < s.length; i++) {
    if (s[i] === ch) n++
  }
  return n
}

function trimWebUrlLength(raw: string): number {
  let end = raw.length
  while (end > 0) {
    const ch = raw[end - 1]
    if (WEB_URL_ALWAYS_TRIM_TAIL.has(ch)) {
      end--
      continue
    }
    const slice = raw.slice(0, end)
    if (ch === ')' && countChar(slice, ')') > countChar(slice, '(')) {
      end--
      continue
    }
    if (ch === ']' && countChar(slice, ']') > countChar(slice, '[')) {
      end--
      continue
    }
    if (ch === '}' && countChar(slice, '}') > countChar(slice, '{')) {
      end--
      continue
    }
    break
  }
  return end
}

type WebWrapMode = 'none' | 'hard' | 'box'

function webWrapMode(line: string, rawEnd: number, colMap: number[], cols: number): WebWrapMode {
  if (cols > 0 && rawEnd === line.length && colMap[rawEnd] >= cols - 1) {
    return 'hard'
  }
  const rest = line.slice(rawEnd)
  if (TRAILING_BORDER_OR_WS_RE.test(rest) && BOX_BORDER_RE.test(rest)) {
    const borderIdx = rest.search(BOX_BORDER_RE)
    if (borderIdx >= 0 && borderIdx <= 2) {
      return 'box'
    }
  }
  return 'none'
}

function nextWebContinuation(line: string, mode: WebWrapMode): Span | null {
  let start = 0
  if (mode === 'hard') {
    if (line.length === 0 || WEB_URL_STOP_RE.test(line[0])) return null
  } else if (mode === 'box') {
    let i = 0
    while (i < line.length && /\s/.test(line[i])) i++
    if (i >= line.length || !BOX_BORDER_RE.test(line[i])) return null
    while (i < line.length && BORDER_OR_WS_CHAR_RE.test(line[i])) i++
    if (i >= line.length || WEB_URL_STOP_RE.test(line[i])) return null
    start = i
  } else {
    return null
  }
  if (/^https?:\/\//i.test(line.slice(start))) return null
  let end = start
  while (end < line.length && !WEB_URL_STOP_RE.test(line[end])) end++
  return end > start ? { start, end } : null
}

/** Finds plain-text http:// and https:// URLs in `lines` whose cell range covers `row`. */
export function findWebUrls(lines: string[], row: number, cols: number): WebUrlCandidate[] {
  if (row < 0 || row >= lines.length) return []

  const colMaps = lines.map(buildColMap)
  const out: WebUrlCandidate[] = []
  const seen = new Set<string>()
  const firstStartRow = Math.max(0, row - 2)

  for (let r = firstStartRow; r <= row; r++) {
    const line0 = lines[r]
    WEB_URL_START_RE.lastIndex = 0
    let match: RegExpExecArray | null
    while ((match = WEB_URL_START_RE.exec(line0)) !== null) {
      const start0 = match.index
      if (start0 > 0 && /[A-Za-z0-9]/.test(line0[start0 - 1])) continue

      let end0 = start0
      while (end0 < line0.length && !WEB_URL_STOP_RE.test(line0[end0])) end0++
      WEB_URL_START_RE.lastIndex = end0

      const segs: Array<{ row: number; start: number; end: number; text: string }> = [
        { row: r, start: start0, end: end0, text: line0.slice(start0, end0) },
      ]

      let curRow = r
      let curEnd = end0
      for (let step = 0; step < 2 && curRow + 1 < lines.length; step++) {
        const mode = webWrapMode(lines[curRow], curEnd, colMaps[curRow], cols)
        if (mode === 'none') break
        const nextSeg = nextWebContinuation(lines[curRow + 1], mode)
        if (!nextSeg) break
        curRow++
        curEnd = nextSeg.end
        segs.push({
          row: curRow,
          start: nextSeg.start,
          end: nextSeg.end,
          text: lines[curRow].slice(nextSeg.start, nextSeg.end),
        })
      }

      const raw = segs.map((s) => s.text).join('')
      const trimmedLen = trimWebUrlLength(raw)
      if (trimmedLen <= 0) continue

      const validUrl = parseValidWebUrl(raw.slice(0, trimmedLen))
      if (!validUrl) continue

      let rem = trimmedLen
      let endRow = segs[0].row
      let endIdx = segs[0].start
      for (const seg of segs) {
        if (rem <= seg.text.length) {
          endRow = seg.row
          endIdx = seg.start + rem
          break
        }
        rem -= seg.text.length
        endRow = seg.row
        endIdx = seg.end
      }
      if (endRow < row || segs[0].row > row || endIdx <= 0) continue

      const cand: WebUrlCandidate = {
        url: validUrl,
        start: { row: segs[0].row, col: colMaps[segs[0].row][segs[0].start] },
        end: { row: endRow, col: colMaps[endRow][endIdx] - 1 },
      }
      const key = `${cand.url}\0${cand.start.row}\0${cand.start.col}\0${cand.end.row}\0${cand.end.col}`
      if (!seen.has(key)) {
        seen.add(key)
        out.push(cand)
      }
    }
  }

  return out
}
