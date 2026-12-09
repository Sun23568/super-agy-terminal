import { describe, expect, test } from 'vitest'
import { findCandidates, findWebUrls } from './link-detect'

describe('findCandidates', () => {
  test('detects single-line and wrapped paths on row 0 from spec example', () => {
    const lines = [
      '配置模板：.worktrees/united-imaging-token-sync/tools/a/Makefile、.worktrees/united-imaging-   ',
      '  token-sync/tools/a/README.md',
    ]
    const got = findCandidates(lines, 0, 120)

    expect(got).toContainEqual({
      path: '.worktrees/united-imaging-token-sync/tools/a/Makefile',
      line: 0,
      col: 0,
      start: { row: 0, col: 10 },
      end: { row: 0, col: 62 },
    })
    expect(got).toContainEqual({
      path: '.worktrees/united-imaging-',
      line: 0,
      col: 0,
      start: { row: 0, col: 65 },
      end: { row: 0, col: 90 },
    })
    expect(got).toContainEqual({
      path: '.worktrees/united-imaging-token-sync/tools/a/README.md',
      line: 0,
      col: 0,
      start: { row: 0, col: 65 },
      end: { row: 1, col: 29 },
    })
  })

  test('returns multi-line wrapped candidate when hovering continuation row 1', () => {
    const lines = [
      '配置模板：.worktrees/united-imaging-token-sync/tools/a/Makefile、.worktrees/united-imaging-   ',
      '  token-sync/tools/a/README.md',
    ]
    const got = findCandidates(lines, 1, 120)

    expect(got).toContainEqual({
      path: '.worktrees/united-imaging-token-sync/tools/a/README.md',
      line: 0,
      col: 0,
      start: { row: 0, col: 65 },
      end: { row: 1, col: 29 },
    })
    expect(got).toContainEqual({
      path: 'token-sync/tools/a/README.md',
      line: 0,
      col: 0,
      start: { row: 1, col: 2 },
      end: { row: 1, col: 29 },
    })
    expect(got.some((c) => c.path.endsWith('Makefile'))).toBe(false)
  })

  test('detects name.ext with :line suffix and plain name.ext', () => {
    expect(findCandidates(['看 app.go:12 和 main.go'], 0, 80)).toEqual([
      {
        path: 'app.go',
        line: 12,
        col: 0,
        start: { row: 0, col: 3 },
        end: { row: 0, col: 11 },
      },
      {
        path: 'main.go',
        line: 0,
        col: 0,
        start: { row: 0, col: 16 },
        end: { row: 0, col: 22 },
      },
    ])
  })

  test('parses Windows drive path with :line:col without treating D: as line', () => {
    expect(findCandidates(['D:\\proj\\a.go:3:5'], 0, 80)).toEqual([
      {
        path: 'D:\\proj\\a.go',
        line: 3,
        col: 5,
        start: { row: 0, col: 0 },
        end: { row: 0, col: 15 },
      },
    ])
  })

  test('preserves file:// prefix and extracts #L10-L20 start line inside markdown link', () => {
    expect(findCandidates(['[x](file:///mnt/d/a.md#L10-L20)'], 0, 80)).toEqual([
      {
        path: 'file:///mnt/d/a.md',
        line: 10,
        col: 0,
        start: { row: 0, col: 4 },
        end: { row: 0, col: 29 },
      },
    ])
  })

  test('ignores numeric versions and http/https URLs', () => {
    expect(findCandidates(['版本 1.2 和 https://x.com/a.js'], 0, 80)).toEqual([])
    expect(findCandidates(['v 1.2.3 http://x.com/b.ts'], 0, 80)).toEqual([])
  })

  test('computes 0-based inclusive cell columns with width-2 CJK characters', () => {
    expect(findCandidates(['看看 我的/a.go'], 0, 80)).toEqual([
      {
        path: '我的/a.go',
        line: 0,
        col: 0,
        start: { row: 0, col: 5 },
        end: { row: 0, col: 13 },
      },
    ])
    // Last char is width-2 CJK: '我'(cols 7..8), '的'(cols 9..10) -> end.col = 10
    expect(findCandidates(['看看 a/我的'], 0, 80)).toEqual([
      {
        path: 'a/我的',
        line: 0,
        col: 0,
        start: { row: 0, col: 5 },
        end: { row: 0, col: 10 },
      },
    ])
  })

  test('strips trailing period and colon punctuation while adjusting end.col', () => {
    expect(findCandidates(['句末 a.go.'], 0, 80)).toEqual([
      {
        path: 'a.go',
        line: 0,
        col: 0,
        start: { row: 0, col: 5 },
        end: { row: 0, col: 8 },
      },
    ])
    expect(findCandidates(['app.go:12:5: error'], 0, 80)).toEqual([
      {
        path: 'app.go',
        line: 12,
        col: 5,
        start: { row: 0, col: 0 },
        end: { row: 0, col: 10 },
      },
    ])
    expect(findCandidates(['句末 a.go:12.'], 0, 80)).toEqual([
      {
        path: 'a.go',
        line: 12,
        col: 0,
        start: { row: 0, col: 5 },
        end: { row: 0, col: 11 },
      },
    ])
  })

  test('supports paths with spaces, Chinese, and parentheses in drive and quoted/backticked spans', () => {
    const winLine = 'D:\\我的 项目\\a (1).md'
    expect(findCandidates([winLine], 0, 80)).toContainEqual({
      path: 'D:\\我的 项目\\a (1).md',
      line: 0,
      col: 0,
      start: { row: 0, col: 0 },
      end: { row: 0, col: 20 },
    })

    const backtickLine = '打开 `/mnt/d/我的 项目/a (1).md` 查看'
    const backtickGot = findCandidates([backtickLine], 0, 80)
    const matching = backtickGot.filter((c) => c.path === '/mnt/d/我的 项目/a (1).md')
    expect(matching).toEqual([
      {
        path: '/mnt/d/我的 项目/a (1).md',
        line: 0,
        col: 0,
        start: { row: 0, col: 6 },
        end: { row: 0, col: 30 },
      },
    ])

    const quotedRel = '编辑 "src/我的 组件/a (1).ts:24:8" 完成'
    expect(findCandidates([quotedRel], 0, 80)).toContainEqual({
      path: 'src/我的 组件/a (1).ts',
      line: 24,
      col: 8,
      start: { row: 0, col: 6 },
      end: { row: 0, col: 32 },
    })

    const unquotedMnt = '查看 /mnt/d/我的 项目/a (1).md，然后继续'
    expect(findCandidates([unquotedMnt], 0, 80)).toContainEqual({
      path: '/mnt/d/我的 项目/a (1).md',
      line: 0,
      col: 0,
      start: { row: 0, col: 5 },
      end: { row: 0, col: 29 },
    })

    const commaSeparated = 'D:\\我的 项目\\a (1).md, D:\\我的 项目\\b (2).md'
    const commaGot = findCandidates([commaSeparated], 0, 80)
    expect(commaGot).toContainEqual({
      path: 'D:\\我的 项目\\a (1).md',
      line: 0,
      col: 0,
      start: { row: 0, col: 0 },
      end: { row: 0, col: 20 },
    })
    expect(commaGot).toContainEqual({
      path: 'D:\\我的 项目\\b (2).md',
      line: 0,
      col: 0,
      start: { row: 0, col: 23 },
      end: { row: 0, col: 43 },
    })

    const parenWrapped = '(D:\\我的 项目\\a (1).md:9:2)'
    expect(findCandidates([parenWrapped], 0, 80)).toContainEqual({
      path: 'D:\\我的 项目\\a (1).md',
      line: 9,
      col: 2,
      start: { row: 0, col: 1 },
      end: { row: 0, col: 25 },
    })
  })

  test('distinguishes CJK delimiter app.go、main.go, app.go:12, #L12, and Windows drive D:\\x vs D:12', () => {
    expect(findCandidates(['app.go、main.go'], 0, 80)).toEqual([
      {
        path: 'app.go',
        line: 0,
        col: 0,
        start: { row: 0, col: 0 },
        end: { row: 0, col: 5 },
      },
      {
        path: 'main.go',
        line: 0,
        col: 0,
        start: { row: 0, col: 8 },
        end: { row: 0, col: 14 },
      },
    ])

    expect(findCandidates(['app.go#L12'], 0, 80)).toEqual([
      {
        path: 'app.go',
        line: 12,
        col: 0,
        start: { row: 0, col: 0 },
        end: { row: 0, col: 9 },
      },
    ])

    expect(findCandidates(['D:\\x'], 0, 80)).toEqual([
      {
        path: 'D:\\x',
        line: 0,
        col: 0,
        start: { row: 0, col: 0 },
        end: { row: 0, col: 3 },
      },
    ])

    expect(findCandidates(['D:\\12'], 0, 80)).toEqual([
      {
        path: 'D:\\12',
        line: 0,
        col: 0,
        start: { row: 0, col: 0 },
        end: { row: 0, col: 4 },
      },
    ])

    expect(findCandidates(['D:12 盘符 D:'], 0, 80)).toEqual([])
  })

  test('caps wrapped path joining at 3 lines and keeps intermediate prefixes covering row', () => {
    const lines = [
      '.worktrees/part1-',
      '  part2-',
      '  part3/',
      '  part4/file.go',
    ]

    const row0 = findCandidates(lines, 0, 20)
    expect(row0.map((c) => c.path)).toEqual([
      '.worktrees/part1-',
      '.worktrees/part1-part2-',
      '.worktrees/part1-part2-part3/',
    ])

    const row1 = findCandidates(lines, 1, 20)
    expect(row1.map((c) => c.path)).toContain('.worktrees/part1-part2-')
    expect(row1.map((c) => c.path)).toContain('.worktrees/part1-part2-part3/')
    expect(row1.some((c) => c.path === '.worktrees/part1-part2-part3/part4/file.go')).toBe(false)

    const row2 = findCandidates(lines, 2, 20)
    expect(row2).toContainEqual({
      path: '.worktrees/part1-part2-part3/',
      line: 0,
      col: 0,
      start: { row: 0, col: 0 },
      end: { row: 2, col: 7 },
    })
    expect(row2).toContainEqual({
      path: 'part2-part3/part4/file.go',
      line: 0,
      col: 0,
      start: { row: 1, col: 2 },
      end: { row: 3, col: 14 },
    })
  })

  test('handles box-drawing TUI borders, dot-wrapped filenames, and out-of-range rows', () => {
    expect(findCandidates(['│ ./src/main.ts │ ../README.md │'], 0, 80)).toEqual([
      {
        path: './src/main.ts',
        line: 0,
        col: 0,
        start: { row: 0, col: 2 },
        end: { row: 0, col: 14 },
      },
      {
        path: '../README.md',
        line: 0,
        col: 0,
        start: { row: 0, col: 18 },
        end: { row: 0, col: 29 },
      },
    ])

    expect(findCandidates(['src/link-detect.', '  test.ts'], 0, 20)).toContainEqual({
      path: 'src/link-detect.test.ts',
      line: 0,
      col: 0,
      start: { row: 0, col: 0 },
      end: { row: 1, col: 8 },
    })

    expect(findCandidates([], 0, 80)).toEqual([])
    expect(findCandidates(['a.go'], -1, 80)).toEqual([])
    expect(findCandidates(['a.go'], 1, 80)).toEqual([])
  })

  test('stitches multi-line wrapped paths inside TUI box-drawing borders on row 0 and row 1', () => {
    const boxed = ['│ .worktrees/a-   │', '│   b/README.md   │']
    const expectedBoxed = {
      path: '.worktrees/a-b/README.md',
      line: 0,
      col: 0,
      start: { row: 0, col: 2 },
      end: { row: 1, col: 14 },
    }

    // Narrow TUI card inside wider terminal (width 19 < cols - 1) and exact-width box (cols = 19)
    expect(findCandidates(boxed, 0, 80)).toContainEqual(expectedBoxed)
    expect(findCandidates(boxed, 1, 80)).toContainEqual(expectedBoxed)
    expect(findCandidates(boxed, 0, 19)).toContainEqual(expectedBoxed)
    expect(findCandidates(boxed, 1, 19)).toContainEqual(expectedBoxed)

    // Indented left border on continuation row without right border, plus :line:col suffix
    const indentedBox = ['  │ .worktrees/a- │', '  │   b/README.md:7:2']
    const expectedIndented = {
      path: '.worktrees/a-b/README.md',
      line: 7,
      col: 2,
      start: { row: 0, col: 4 },
      end: { row: 1, col: 20 },
    }

    expect(findCandidates(indentedBox, 0, 80)).toContainEqual(expectedIndented)
    expect(findCandidates(indentedBox, 1, 80)).toContainEqual(expectedIndented)
  })
})

describe('findWebUrls', () => {
  test('detects http/https URLs with query, fragment, ports, IPv6, and wide CJK offsets', () => {
    expect(findWebUrls(['打开 https://example.com/a?b=1&c=2#top。'], 0, 80)).toEqual([
      {
        url: 'https://example.com/a?b=1&c=2#top',
        start: { row: 0, col: 5 },
        end: { row: 0, col: 37 },
      },
    ])

    expect(findWebUrls(['服务地址：http://[::1]:8080/health，本地 http://localhost:5173/'], 0, 80)).toEqual([
      {
        url: 'http://[::1]:8080/health',
        start: { row: 0, col: 10 },
        end: { row: 0, col: 33 },
      },
      {
        url: 'http://localhost:5173/',
        start: { row: 0, col: 41 },
        end: { row: 0, col: 62 },
      },
    ])
  })

  test('strips trailing punctuation while preserving balanced parentheses inside URLs', () => {
    expect(findWebUrls(['(https://example.com/docs)'], 0, 80)).toEqual([
      {
        url: 'https://example.com/docs',
        start: { row: 0, col: 1 },
        end: { row: 0, col: 24 },
      },
    ])

    expect(findWebUrls(['看 https://en.wikipedia.org/wiki/Go_(programming_language).'], 0, 80)).toEqual([
      {
        url: 'https://en.wikipedia.org/wiki/Go_(programming_language)',
        start: { row: 0, col: 3 },
        end: { row: 0, col: 57 },
      },
    ])

    expect(findWebUrls(['[文档](https://example.com/a(1)/b), `https://a.dev/x`;'], 0, 80)).toEqual([
      {
        url: 'https://example.com/a(1)/b',
        start: { row: 0, col: 7 },
        end: { row: 0, col: 32 },
      },
      {
        url: 'https://a.dev/x',
        start: { row: 0, col: 37 },
        end: { row: 0, col: 51 },
      },
    ])
  })

  test('stitches multi-line wrapped URLs at terminal edge and inside TUI box borders', () => {
    const wrapped = [
      'Login: https://auth.example.com/oauth',
      '/authorize?client_id=abc&state=123',
      'done',
    ]
    const expected = {
      url: 'https://auth.example.com/oauth/authorize?client_id=abc&state=123',
      start: { row: 0, col: 7 },
      end: { row: 1, col: 33 },
    }
    expect(findWebUrls(wrapped, 0, 37)).toEqual([expected])
    expect(findWebUrls(wrapped, 1, 37)).toEqual([expected])
    expect(findWebUrls(wrapped, 2, 37)).toEqual([])

    const boxed = ['│ https://example.com/very- │', '│ long/path/page.html       │']
    const expectedBoxed = {
      url: 'https://example.com/very-long/path/page.html',
      start: { row: 0, col: 2 },
      end: { row: 1, col: 20 },
    }
    expect(findWebUrls(boxed, 0, 80)).toEqual([expectedBoxed])
    expect(findWebUrls(boxed, 1, 80)).toEqual([expectedBoxed])
  })

  test('ignores bare schemes, non-http protocols, and out-of-range rows', () => {
    expect(findWebUrls(['https:// http:/// ftp://a.com file:///D:/a.go vscode://file/a'], 0, 80)).toEqual([])
    expect(findWebUrls([], 0, 80)).toEqual([])
    expect(findWebUrls(['https://example.com'], -1, 80)).toEqual([])
    expect(findWebUrls(['https://example.com'], 1, 80)).toEqual([])
  })
})
