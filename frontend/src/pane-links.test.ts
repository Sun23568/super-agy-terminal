import { describe, expect, test, vi } from 'vitest'
import type { ILink } from '@xterm/xterm'
import {
  LINK_CACHE_MAX_ENTRIES,
  LINK_CACHE_TTL_MS,
  createPaneLinks,
  dedupeOverlapping,
  isLinkOpenClick,
  isOscLinkSupported,
  parseOscFileUri,
  toBufferRange,
  type BufferLike,
  type ResolvedCandidate,
} from './pane-links'

function mockBuffer(lines: string[]): BufferLike {
  return {
    get length() {
      return lines.length
    },
    getLine(y: number) {
      if (y < 0 || y >= lines.length) return undefined
      const raw = lines[y]
      return {
        translateToString(trimRight = false) {
          return trimRight ? raw.replace(/\s+$/, '') : raw
        },
      }
    },
  }
}

function provideLinksAsync(
  provide: (y: number, cb: (links: ILink[] | undefined) => void) => void,
  y: number,
): Promise<ILink[] | undefined> {
  return new Promise((resolve) => {
    provide(y, resolve)
  })
}

describe('toBufferRange', () => {
  test('converts 0-based inclusive candidate cells to 1-based inclusive xterm buffer range', () => {
    expect(
      toBufferRange(
        {
          start: { row: 0, col: 0 },
          end: { row: 0, col: 5 },
        },
        0,
      ),
    ).toEqual({
      start: { x: 1, y: 1 },
      end: { x: 6, y: 1 },
    })

    // Multi-line wrapped candidate inside a shifted window starting at buffer index 10
    expect(
      toBufferRange(
        {
          start: { row: 2, col: 65 },
          end: { row: 3, col: 29 },
        },
        10,
      ),
    ).toEqual({
      start: { x: 66, y: 13 },
      end: { x: 30, y: 14 },
    })
  })
})

describe('dedupeOverlapping', () => {
  test('drops shorter prefix or suffix ranges covered by a longer multi-line resolved candidate', () => {
    const candidates: ResolvedCandidate[] = [
      {
        path: '.worktrees/a/Makefile',
        resolved: 'D:\\proj\\.worktrees\\a\\Makefile',
        line: 0,
        col: 0,
        start: { row: 0, col: 10 },
        end: { row: 0, col: 30 },
      },
      {
        path: '.worktrees/united-',
        resolved: 'D:\\proj\\.worktrees\\united-',
        line: 0,
        col: 0,
        start: { row: 0, col: 34 },
        end: { row: 0, col: 51 },
      },
      {
        path: '.worktrees/united-sync/README.md',
        resolved: 'D:\\proj\\.worktrees\\united-sync\\README.md',
        line: 0,
        col: 0,
        start: { row: 0, col: 34 },
        end: { row: 1, col: 18 },
      },
      {
        path: 'sync/README.md',
        resolved: 'D:\\proj\\sync\\README.md',
        line: 0,
        col: 0,
        start: { row: 1, col: 5 },
        end: { row: 1, col: 18 },
      },
    ]

    expect(dedupeOverlapping(candidates, 80).map((c) => c.path)).toEqual([
      '.worktrees/a/Makefile',
      '.worktrees/united-sync/README.md',
    ])
  })

  test('drops shorter sub-token inside a quoted or spaced path while keeping disjoint links', () => {
    const candidates: ResolvedCandidate[] = [
      {
        path: '/mnt/d/我的',
        resolved: 'D:\\我的',
        line: 0,
        col: 0,
        start: { row: 0, col: 6 },
        end: { row: 0, col: 16 },
      },
      {
        path: '/mnt/d/我的 项目/a (1).md',
        resolved: 'D:\\我的 项目\\a (1).md',
        line: 0,
        col: 0,
        start: { row: 0, col: 6 },
        end: { row: 0, col: 30 },
      },
      {
        path: 'app.go',
        resolved: 'D:\\proj\\app.go',
        line: 12,
        col: 0,
        start: { row: 0, col: 35 },
        end: { row: 0, col: 43 },
      },
    ]

    expect(dedupeOverlapping(candidates, 80).map((c) => c.path)).toEqual([
      '/mnt/d/我的 项目/a (1).md',
      'app.go',
    ])
  })
})

describe('parseOscFileUri', () => {
  test('ignores non-file protocols and empty/bare file schemes', () => {
    expect(parseOscFileUri('https://example.com/a.go#L10')).toBeNull()
    expect(parseOscFileUri('http://localhost:8080/a.go:10')).toBeNull()
    expect(parseOscFileUri('vscode://file/D:/a.go:10')).toBeNull()
    expect(parseOscFileUri('javascript:alert(1)')).toBeNull()
    expect(parseOscFileUri('mailto:a@b.com')).toBeNull()
    expect(parseOscFileUri('')).toBeNull()
    expect(parseOscFileUri('file://')).toBeNull()
    expect(parseOscFileUri('file:///')).toBeNull()
    expect(parseOscFileUri('file:///#L10')).toBeNull()
  })

  test('parses #L12, #L10-L20, :12, and :12:3 suffixes case-insensitively', () => {
    expect(parseOscFileUri('file:///mnt/d/a.md#L10-L20')).toEqual({
      path: 'file:///mnt/d/a.md',
      line: 10,
      col: 0,
    })
    expect(parseOscFileUri('FILE:///mnt/d/a%20b/c%231.md#L12')).toEqual({
      path: 'FILE:///mnt/d/a%20b/c%231.md',
      line: 12,
      col: 0,
    })
    expect(parseOscFileUri('file:///mnt/d/a.md#L14:6')).toEqual({
      path: 'file:///mnt/d/a.md',
      line: 14,
      col: 6,
    })
    expect(parseOscFileUri('file:///D:/proj/app.go:24:8')).toEqual({
      path: 'file:///D:/proj/app.go',
      line: 24,
      col: 8,
    })
    expect(parseOscFileUri('file:///D:/proj/app.go:24')).toEqual({
      path: 'file:///D:/proj/app.go',
      line: 24,
      col: 0,
    })
    expect(parseOscFileUri('file://wsl.localhost/AgentDeck/home/agentdeck/x.go:9')).toEqual({
      path: 'file://wsl.localhost/AgentDeck/home/agentdeck/x.go',
      line: 9,
      col: 0,
    })
    expect(
      parseOscFileUri(
        'file:///mnt/d/image-ruoshu/%E6%9C%AC%E5%9C%B0%E6%95%B0%E6%8D%AE/shootout/8_qwen21_official_selfie_v.png',
      ),
    ).toEqual({
      path: 'file:///mnt/d/image-ruoshu/%E6%9C%AC%E5%9C%B0%E6%95%B0%E6%8D%AE/shootout/8_qwen21_official_selfie_v.png',
      line: 0,
      col: 0,
    })
    expect(
      parseOscFileUri('file:///mnt/d/image-ruoshu/%E6%9C%AC%E5%9C%B0%E6%95%B0%E6%8D%AE/note.md#L10-L20'),
    ).toEqual({
      path: 'file:///mnt/d/image-ruoshu/%E6%9C%AC%E5%9C%B0%E6%95%B0%E6%8D%AE/note.md',
      line: 10,
      col: 0,
    })
    expect(
      isOscLinkSupported(
        'file:///mnt/d/image-ruoshu/%E6%9C%AC%E5%9C%B0%E6%95%B0%E6%8D%AE/shootout/8_qwen21_official_selfie_v.png',
      ),
    ).toBe(true)
  })

  test('preserves drive roots, numeric filenames, and non-line fragments safely', () => {
    expect(parseOscFileUri('file:///D:/12')).toEqual({
      path: 'file:///D:/12',
      line: 0,
      col: 0,
    })
    expect(parseOscFileUri('file:///D:')).toEqual({
      path: 'file:///D:',
      line: 0,
      col: 0,
    })
    expect(parseOscFileUri('file:///mnt/d/a.md#section:2')).toEqual({
      path: 'file:///mnt/d/a.md',
      line: 0,
      col: 0,
    })
  })
})

describe('createPaneLinks', () => {
  test('extracts +/-3 window, deduplicates resolvePaths input, builds 1-based multi-line links, and opens in VS Code', async () => {
    const lines = [
      'outside_top.go',
      '1: intro',
      '2: note',
      '3: line before',
      '看 app.go:12:3、app.go:40、missing.go 和 .worktrees/feat-',
      '  branch/README.md',
      '6: after 1',
      '7: after 2',
      'outside_bottom.go',
    ]
    const resolvePaths = vi.fn(async (_paneId: string, cands: string[]) =>
      cands.map((p) => {
        if (p === 'app.go') return 'D:\\proj\\app.go'
        if (p === '.worktrees/feat-') return 'D:\\proj\\.worktrees\\feat-'
        if (p === '.worktrees/feat-branch/README.md') return 'D:\\proj\\.worktrees\\feat-branch\\README.md'
        return ''
      }),
    )
    const openInEditor = vi.fn(async () => {})
    const toasts: string[] = []

    const links = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer(lines),
      getCols: () => 80,
      isDisposed: () => false,
      resolvePaths,
      openInEditor,
      onToast: (m) => toasts.push(m),
    })

    // Hover buffer line 5 (1-based -> bufIdx 4, window 1..7)
    const result = await provideLinksAsync(links.provideLinks, 5)
    expect(resolvePaths).toHaveBeenCalledTimes(1)
    const passedPaths = resolvePaths.mock.calls[0][1]
    // 'app.go' appeared twice on the line; resolvePaths receives it only once
    expect(passedPaths.filter((p) => p === 'app.go')).toHaveLength(1)
    expect(passedPaths).toContain('missing.go')
    expect(passedPaths).toContain('.worktrees/feat-branch/README.md')
    expect(passedPaths).not.toContain('outside_top.go')
    expect(passedPaths).not.toContain('outside_bottom.go')

    // '.worktrees/feat-' is dropped in favor of longer '.worktrees/feat-branch/README.md'; 'missing.go' filtered out
    expect(result?.map((l) => ({ text: l.text, range: l.range }))).toEqual([
      {
        text: 'app.go',
        range: { start: { x: 4, y: 5 }, end: { x: 14, y: 5 } },
      },
      {
        text: 'app.go',
        range: { start: { x: 17, y: 5 }, end: { x: 25, y: 5 } },
      },
      {
        text: '.worktrees/feat-branch/README.md',
        range: { start: { x: 42, y: 5 }, end: { x: 18, y: 6 } },
      },
    ])

    // Plain left-click without Ctrl must not open the file.
    result![0].activate({ ctrlKey: false } as MouseEvent, result![0].text)
    await new Promise((r) => setTimeout(r, 10))
    expect(openInEditor).not.toHaveBeenCalled()

    // Ctrl+click opens the file at line/col.
    result![0].activate({ ctrlKey: true } as MouseEvent, result![0].text)
    await vi.waitFor(() => {
      expect(openInEditor).toHaveBeenCalledWith('D:\\proj\\app.go', 12, 3)
    })

    result![2].activate({ ctrlKey: true } as MouseEvent, result![2].text)
    await vi.waitFor(() => {
      expect(openInEditor).toHaveBeenCalledWith('D:\\proj\\.worktrees\\feat-branch\\README.md', 0, 0)
    })
    expect(toasts).toEqual([])
  })

  test('toasts backend error messages (Error or string) and falls back when empty', async () => {
    const toasts: string[] = []
    let nextReject: unknown = new Error('无法用系统默认程序打开：D:\\proj\\a.xlsx')
    const links = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer(['编辑 main.ts:7']),
      getCols: () => 80,
      isDisposed: () => false,
      resolvePaths: async () => ['D:\\proj\\src\\main.ts'],
      openInEditor: async () => {
        throw nextReject
      },
      onToast: (m) => toasts.push(m),
    })

    const result = await provideLinksAsync(links.provideLinks, 1)
    expect(result).toHaveLength(1)

    result![0].activate({ ctrlKey: true } as MouseEvent, result![0].text)
    await vi.waitFor(() => {
      expect(toasts).toEqual(['无法用系统默认程序打开：D:\\proj\\a.xlsx'])
    })

    nextReject = '为防止误运行，已拦截用系统默认程序打开：D:\\proj\\a.exe'
    result![0].activate({ ctrlKey: true } as MouseEvent, result![0].text)
    await vi.waitFor(() => {
      expect(toasts).toEqual([
        '无法用系统默认程序打开：D:\\proj\\a.xlsx',
        '为防止误运行，已拦截用系统默认程序打开：D:\\proj\\a.exe',
      ])
    })

    nextReject = '   '
    result![0].activate({ ctrlKey: true } as MouseEvent, result![0].text)
    await vi.waitFor(() => {
      expect(toasts).toEqual([
        '无法用系统默认程序打开：D:\\proj\\a.xlsx',
        '为防止误运行，已拦截用系统默认程序打开：D:\\proj\\a.exe',
        '无法打开：D:\\proj\\src\\main.ts',
      ])
    })
  })

  test('caches window results for 30s, returns fresh ILink objects, expires at 30s, and clears on dispose', async () => {
    let clock = 1_000
    const resolvePaths = vi.fn(async () => ['D:\\proj\\app.go'])
    const links = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer(['app.go:5']),
      getCols: () => 80,
      isDisposed: () => false,
      resolvePaths,
      openInEditor: async () => {},
      now: () => clock,
    })

    const first = await provideLinksAsync(links.provideLinks, 1)
    expect(resolvePaths).toHaveBeenCalledTimes(1)
    expect(first).toHaveLength(1)
    // Simulate xterm Linkifier mutating link.decorations on first hover
    first![0].decorations = { pointerCursor: false, underline: false }

    clock += LINK_CACHE_TTL_MS - 1
    const second = await provideLinksAsync(links.provideLinks, 1)
    expect(resolvePaths).toHaveBeenCalledTimes(1)
    expect(second).toHaveLength(1)
    expect(second![0]).not.toBe(first![0])
    expect(second![0].decorations).toBeUndefined()

    // Expiry at +30s triggers a fresh resolvePaths call
    clock += 1
    await provideLinksAsync(links.provideLinks, 1)
    expect(resolvePaths).toHaveBeenCalledTimes(2)

    // clear() invalidates cache immediately
    links.clear()
    await provideLinksAsync(links.provideLinks, 1)
    expect(resolvePaths).toHaveBeenCalledTimes(3)
  })

  test('caps cache entries at LINK_CACHE_MAX_ENTRIES', async () => {
    const lines = Array.from({ length: LINK_CACHE_MAX_ENTRIES + 5 }, (_, i) => `dir${i}/file.go`)
    const resolvePaths = vi.fn(async (_id: string, cands: string[]) => cands.map((c) => `D:\\${c}`))

    // Isolate single-line buffers so each call gets a distinct cache key
    let activeLine = ''
    const links = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer([activeLine]),
      getCols: () => 80,
      isDisposed: () => false,
      resolvePaths,
      openInEditor: async () => {},
      now: () => 5_000,
    })

    for (const line of lines) {
      activeLine = line
      await provideLinksAsync(links.provideLinks, 1)
    }
    const callsAfterFill = resolvePaths.mock.calls.length

    // Most recent entry is still cached
    activeLine = lines[lines.length - 1]
    await provideLinksAsync(links.provideLinks, 1)
    expect(resolvePaths).toHaveBeenCalledTimes(callsAfterFill)

    // Oldest entry was evicted once capacity was exceeded
    activeLine = lines[0]
    await provideLinksAsync(links.provideLinks, 1)
    expect(resolvePaths).toHaveBeenCalledTimes(callsAfterFill + 1)
  })

  test('calls cb(undefined) safely when disposed before/during resolvePaths, on rejection, or out-of-bounds y', async () => {
    let disposed = false
    let finishResolve!: (v: string[]) => void
    const resolvePaths = vi.fn(
      () =>
        new Promise<string[]>((res) => {
          finishResolve = res
        }),
    )

    const links = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer(['app.go']),
      getCols: () => 80,
      isDisposed: () => disposed,
      resolvePaths,
      openInEditor: async () => {},
    })

    // Out-of-bounds y
    expect(await provideLinksAsync(links.provideLinks, 0)).toBeUndefined()
    expect(await provideLinksAsync(links.provideLinks, 2)).toBeUndefined()
    expect(resolvePaths).not.toHaveBeenCalled()

    // Disposed while resolvePaths is in flight
    const inflight = provideLinksAsync(links.provideLinks, 1)
    expect(resolvePaths).toHaveBeenCalledTimes(1)
    disposed = true
    finishResolve(['D:\\proj\\app.go'])
    expect(await inflight).toBeUndefined()

    // Disposed before provideLinks
    expect(await provideLinksAsync(links.provideLinks, 1)).toBeUndefined()
    expect(resolvePaths).toHaveBeenCalledTimes(1)

    // Rejection from resolvePaths returns undefined without throwing or caching failure
    disposed = false
    let shouldReject = true
    const flakyLinks = createPaneLinks({
      paneId: 'p2',
      getBuffer: () => mockBuffer(['app.go']),
      getCols: () => 80,
      isDisposed: () => false,
      resolvePaths: async () => {
        if (shouldReject) throw new Error('ipc error')
        return ['D:\\proj\\app.go']
      },
      openInEditor: async () => {},
    })
    expect(await provideLinksAsync(flakyLinks.provideLinks, 1)).toBeUndefined()
    shouldReject = false
    const recovered = await provideLinksAsync(flakyLinks.provideLinks, 1)
    expect(recovered).toHaveLength(1)
  })

  test('handles OSC 8 file:// links, ignores other protocols, and toasts on openInEditor failure', async () => {
    const resolvePaths = vi.fn(async (_id: string, cands: string[]) =>
      cands.map((u) => (u === 'file:///mnt/d/a.md' ? 'D:\\a.md' : '')),
    )
    let failOpen = false
    const openInEditor = vi.fn(async () => {
      if (failOpen) throw new Error('无法用 VS Code 打开：D:\\a.md')
    })
    const toasts: string[] = []

    const links = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer([]),
      getCols: () => 80,
      isDisposed: () => false,
      resolvePaths,
      openInEditor,
      onToast: (m) => toasts.push(m),
    })

    const ctrlClick = { ctrlKey: true } as MouseEvent
    const plainClick = { ctrlKey: false } as MouseEvent

    // Plain click without Ctrl is ignored even for valid file:// links.
    await links.activateOscLink('file:///mnt/d/a.md#L10-L20', plainClick)
    expect(resolvePaths).not.toHaveBeenCalled()
    expect(openInEditor).not.toHaveBeenCalled()

    // Non-file:// protocols ignored without backend calls
    await links.activateOscLink('https://example.com/a.md#L10', ctrlClick)
    await links.activateOscLink('javascript:alert(1)', ctrlClick)
    expect(resolvePaths).not.toHaveBeenCalled()

    // Non-existent file:// resolves to "" and does not open or toast
    await links.activateOscLink('file:///mnt/d/missing.md#L5', ctrlClick)
    expect(resolvePaths).toHaveBeenCalledWith('p1', ['file:///mnt/d/missing.md'])
    expect(openInEditor).not.toHaveBeenCalled()
    expect(toasts).toEqual([])

    // Existing file:// with #L10-L20 opens in VS Code at line 10 on Ctrl+click
    await links.activateOscLink('file:///mnt/d/a.md#L10-L20', ctrlClick)
    expect(resolvePaths).toHaveBeenLastCalledWith('p1', ['file:///mnt/d/a.md'])
    expect(openInEditor).toHaveBeenCalledWith('D:\\a.md', 10, 0)
    expect(toasts).toEqual([])

    // Failure in openInEditor emits toast
    failOpen = true
    await links.activateOscLink('file:///mnt/d/a.md#L10-L20', ctrlClick)
    expect(toasts).toEqual(['无法用 VS Code 打开：D:\\a.md'])
  })

  test('isLinkOpenClick requires ctrlKey and link hover/leave hooks fire', async () => {
    expect(isLinkOpenClick({ ctrlKey: true })).toBe(true)
    expect(isLinkOpenClick({ ctrlKey: false })).toBe(false)
    expect(isLinkOpenClick(undefined)).toBe(false)

    const onHoverLink = vi.fn()
    const onLeaveLink = vi.fn()
    const links = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer(['app.go:8']),
      getCols: () => 80,
      isDisposed: () => false,
      resolvePaths: async () => ['D:\\proj\\app.go'],
      openInEditor: async () => {},
      onHoverLink,
      onLeaveLink,
    })

    const result = await provideLinksAsync(links.provideLinks, 1)
    const ev = { clientX: 120, clientY: 80 } as MouseEvent
    result![0].hover?.(ev, 'app.go')
    expect(onHoverLink).toHaveBeenCalledWith(ev, 'D:\\proj\\app.go')
    result![0].leave?.(ev, 'app.go')
    expect(onLeaveLink).toHaveBeenCalledTimes(1)
  })

  test('opens OSC 8 http/https links via openExternalUrl on Ctrl+click, ignores dangerous schemes, and supports hover check', async () => {
    expect(isOscLinkSupported('https://example.com/a')).toBe(true)
    expect(isOscLinkSupported('http://localhost:8080')).toBe(true)
    expect(isOscLinkSupported('file:///mnt/d/a.md#L10')).toBe(true)
    expect(isOscLinkSupported('javascript:alert(1)')).toBe(false)
    expect(isOscLinkSupported('mailto:a@b.com')).toBe(false)
    expect(isOscLinkSupported('https://')).toBe(false)

    const resolvePaths = vi.fn(async () => [''])
    const openInEditor = vi.fn(async () => {})
    let failExternal = false
    const openExternalUrl = vi.fn(async () => {
      if (failExternal) throw new Error('无法在浏览器打开：https://example.com/fail')
    })
    const toasts: string[] = []

    const links = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer([]),
      getCols: () => 80,
      isDisposed: () => false,
      resolvePaths,
      openInEditor,
      openExternalUrl,
      onToast: (m) => toasts.push(m),
    })

    const ctrlClick = { ctrlKey: true } as MouseEvent
    const plainClick = { ctrlKey: false } as MouseEvent

    await links.activateOscLink('https://example.com/docs', plainClick)
    expect(openExternalUrl).not.toHaveBeenCalled()

    await links.activateOscLink('javascript:alert(1)', ctrlClick)
    await links.activateOscLink('mailto:a@b.com', ctrlClick)
    expect(openExternalUrl).not.toHaveBeenCalled()

    await links.activateOscLink('https://example.com/docs?q=1#top', ctrlClick)
    expect(resolvePaths).not.toHaveBeenCalled()
    expect(openInEditor).not.toHaveBeenCalled()
    expect(openExternalUrl).toHaveBeenCalledWith('https://example.com/docs?q=1#top')

    failExternal = true
    await links.activateOscLink('https://example.com/fail', ctrlClick)
    expect(toasts).toEqual(['无法在浏览器打开：https://example.com/fail'])
  })

  test('detects plain-text web URLs without resolvePaths IPC, mixes with file links, and deduplicates wrapped overlaps', async () => {
    const resolvePaths = vi.fn(async (_id: string, cands: string[]) =>
      cands.map((c) => (c === 'app.go' ? 'D:\\proj\\app.go' : '')),
    )
    const openInEditor = vi.fn(async () => {})
    const openExternalUrl = vi.fn(async () => {})
    const onHoverLink = vi.fn()

    // 1. Web URL only line: zero resolvePaths IPC calls.
    const webOnly = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer(['打开 https://example.com/home 查看']),
      getCols: () => 80,
      isDisposed: () => false,
      resolvePaths,
      openInEditor,
      openExternalUrl,
      onHoverLink,
    })

    const webLinks = await provideLinksAsync(webOnly.provideLinks, 1)
    expect(resolvePaths).not.toHaveBeenCalled()
    expect(webLinks).toHaveLength(1)
    expect(webLinks![0].text).toBe('https://example.com/home')

    const hoverEv = { clientX: 50, clientY: 30 } as MouseEvent
    webLinks![0].hover?.(hoverEv, webLinks![0].text)
    expect(onHoverLink).toHaveBeenCalledWith(hoverEv, 'https://example.com/home')

    webLinks![0].activate({ ctrlKey: false } as MouseEvent, webLinks![0].text)
    await new Promise((r) => setTimeout(r, 10))
    expect(openExternalUrl).not.toHaveBeenCalled()

    webLinks![0].activate({ ctrlKey: true } as MouseEvent, webLinks![0].text)
    await vi.waitFor(() => {
      expect(openExternalUrl).toHaveBeenCalledWith('https://example.com/home')
    })

    // 2. Mixed line: both web URL and local file link work together.
    const mixed = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer(['参考 https://a.dev/doc 和 app.go:9']),
      getCols: () => 80,
      isDisposed: () => false,
      resolvePaths,
      openInEditor,
      openExternalUrl,
    })
    const mixedLinks = await provideLinksAsync(mixed.provideLinks, 1)
    expect(mixedLinks?.map((l) => l.text)).toEqual(['https://a.dev/doc', 'app.go'])

    // 3. Wrapped URL ending on row 2 whose tail looks like existing 'app.go': full wrapped URL wins!
    const wrappedOverlap = createPaneLinks({
      paneId: 'p1',
      getBuffer: () => mockBuffer(['https://github.com/org/repo/blob/main/', 'app.go']),
      getCols: () => 38,
      isDisposed: () => false,
      resolvePaths,
      openInEditor,
      openExternalUrl,
    })
    const row2Links = await provideLinksAsync(wrappedOverlap.provideLinks, 2)
    expect(row2Links?.map((l) => l.text)).toEqual(['https://github.com/org/repo/blob/main/app.go'])
  })
})
