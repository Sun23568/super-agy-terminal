import { describe, expect, test } from 'vitest'
import {
  MIN_ALERT_RUN,
  STATUS_ENABLED,
  T_ECHO,
  T_QUIET,
  WAIT_PATTERNS,
  clearUnread,
  elapsed,
  initialStatus,
  onKey,
  onOutput,
  onTick,
  titleSummary,
  type TickCtx,
} from './status'

function makeCtx(overrides: Partial<TickCtx> = {}): TickCtx {
  return {
    now: 0,
    mode: 'agy',
    focused: false,
    windowActive: true,
    screenText: () => '',
    signal: 'answered',
    ...overrides,
  }
}

describe('status constants', () => {
  test('exports expected defaults', () => {
    expect(T_QUIET).toBe(3000)
    expect(T_ECHO).toBe(300)
    expect(MIN_ALERT_RUN).toBe(3000)
    expect(WAIT_PATTERNS.length).toBeGreaterThan(0)
    expect(STATUS_ENABLED).toBe(true)
  })
})

describe('status state machine', () => {
  test.each([
    ['Waiting for approval: Continue? [y/N]', 'approval'],
    ['Do you trust the contents of this project?\n> Yes, I trust this folder\n  No, exit', 'approval'],
    ['是否允许这次操作？', 'approval'],
    ['Waiting for your answer', 'waiting'],
    ['请选择一项', 'waiting'],
    ['Error: Authentication failed', 'failed'],
  ])('recognizes %s without treating silence as completion', (text, expected) => {
    const ctx = makeCtx({ now: 3000, screenText: () => text })
    const first = onTick(onKey(initialStatus(0), 0, true), ctx)
    expect(first.state.status).toBe(expected)
    expect(first.notify).toBe(true)
    const redraw = onOutput(first.state, 4000)
    expect(onTick(redraw, { ...ctx, now: 7000 }).notify).toBe(false)
    const next = onKey(first.state, 9000, true)
    expect(next.status).toBe('running')
    expect(next.unread).toBe(false)
    expect(elapsed(next, 72000)).toBe('1:03')
  })

  test('waits for a response, keeps active tools running, and distinguishes unknown silence', () => {
    const submitted = onKey(initialStatus(0), 10000, true)
    const waiting = onTick(submitted, makeCtx({ now: 13000, signal: 'unknown' }))
    expect(waiting.state.status).toBe('running')
    const quiet = onTick(waiting.state, makeCtx({ now: 18000, signal: 'unknown' }))
    expect(quiet.state.status).toBe('quiet')
    expect(quiet.notify).toBe(false)
    expect(onTick(quiet.state, makeCtx({ now: 20000, signal: 'working' })).state.status).toBe('running')
    expect(onTick(quiet.state, makeCtx({ now: 20000, signal: 'answered' })).state.status).toBe('done')
    expect(onTick(quiet.state, makeCtx({ now: 20000, screenText: () => 'esc to interrupt' })).state.status).toBe('running')
  })

  test('does not match approvals in old output or change an exited pane', () => {
    const ctx = makeCtx({ now: 9000, screenText: () => 'Waiting for approval\na\nb\nc\nd\ne\nf' })
    expect(onTick(initialStatus(0), ctx).state.status).toBe('done')
    const exited = { ...initialStatus(0), status: 'exited' as const }
    expect(onTick(onOutput(exited, 1000), ctx).state).toBe(exited)
  })

  test('starts running', () => {
    const s = initialStatus(0)
    expect(s.status).toBe('running')
    expect(s.runStart).toBe(0)
    expect(s.armed).toBe(false)
    expect(s.unread).toBe(false)
  })

  test('immediate output after initialStatus is not treated as echo', () => {
    let s = initialStatus(0)
    s = onOutput(s, 50)
    expect(s.lastOutput).toBe(50)
  })

  test('quiet after T_QUIET becomes done', () => {
    let s = initialStatus(0)
    s = onOutput(s, 0)

    const before = onTick(s, makeCtx({ now: 2999 }))
    expect(before.state.status).toBe('running')
    expect(before.notify).toBe(false)

    const atQuiet = onTick(before.state, makeCtx({ now: 3000 }))
    expect(atQuiet.state.status).toBe('done')
    expect(atQuiet.notify).toBe(false)
  })

  test('echo within T_ECHO is ignored', () => {
    let s = initialStatus(0)
    s = onOutput(s, 0)
    s = onKey(s, 1000, false)
    s = onOutput(s, 1200)

    const res = onTick(s, makeCtx({ now: 3000 }))
    expect(res.state.status).toBe('done')
  })

  test('output at or after T_ECHO is not ignored', () => {
    let s = initialStatus(0)
    s = onOutput(s, 0)
    s = onKey(s, 1000, false)
    s = onOutput(s, 1300)

    const res = onTick(s, makeCtx({ now: 3000 }))
    expect(res.state.status).toBe('running')
  })

  test('output after done restarts running and updates runStart', () => {
    let s = initialStatus(0)
    s = onOutput(s, 0)
    s = onTick(s, makeCtx({ now: 3000 })).state
    expect(s.status).toBe('done')

    s = onOutput(s, 5000)
    expect(s.status).toBe('running')
    expect(s.runStart).toBe(5000)
    expect(s.lastOutput).toBe(5000)
  })

  test('no notify before first Enter', () => {
    let s = initialStatus(0)
    s = onKey(s, 100, false)
    s = onOutput(s, 3000)
    const res = onTick(s, makeCtx({ now: 6000, focused: false, windowActive: false }))
    expect(res.state.status).toBe('done')
    expect(res.state.unread).toBe(false)
    expect(res.notify).toBe(false)
  })

  test('armed persists across subsequent non-Enter keys', () => {
    let s = initialStatus(0)
    s = onKey(s, 100, true)
    s = onKey(s, 200, false)
    expect(s.armed).toBe(true)
  })

  test('no notify when run shorter than MIN_ALERT_RUN', () => {
    let s = initialStatus(0)
    s = onKey(s, 0, true)
    s = onOutput(s, 2999)
    const res = onTick(s, makeCtx({ now: 5999, focused: false, windowActive: false }))
    expect(res.state.status).toBe('done')
    expect(res.state.unread).toBe(false)
    expect(res.notify).toBe(false)
  })

  test('notify when run spans at least MIN_ALERT_RUN', () => {
    let s = initialStatus(0)
    s = onKey(s, 0, true)
    s = onOutput(s, 3000)
    const res = onTick(s, makeCtx({ now: 6000, focused: false, windowActive: true }))
    expect(res.state.status).toBe('done')
    expect(res.state.unread).toBe(true)
    expect(res.notify).toBe(true)
  })

  test('notify when unfocused', () => {
    let s = initialStatus(0)
    s = onKey(s, 0, true)
    s = onOutput(s, 3000)
    const res = onTick(s, makeCtx({ now: 6000, focused: false, windowActive: true }))
    expect(res.state.status).toBe('done')
    expect(res.state.unread).toBe(true)
    expect(res.notify).toBe(true)
  })

  test('notify when focused but window inactive', () => {
    let s = initialStatus(0)
    s = onKey(s, 0, true)
    s = onOutput(s, 3000)
    const res = onTick(s, makeCtx({ now: 6000, focused: true, windowActive: false }))
    expect(res.state.status).toBe('done')
    expect(res.state.unread).toBe(true)
    expect(res.notify).toBe(true)
  })

  test('no notify when focused and window active', () => {
    let s = initialStatus(0)
    s = onKey(s, 0, true)
    s = onOutput(s, 3000)
    const res = onTick(s, makeCtx({ now: 6000, focused: true, windowActive: true }))
    expect(res.state.status).toBe('done')
    expect(res.state.unread).toBe(false)
    expect(res.notify).toBe(false)
  })

  test('plain mode never notifies', () => {
    let s = initialStatus(0)
    s = onKey(s, 0, true)
    s = onOutput(s, 3000)
    const res = onTick(
      s,
      makeCtx({
        now: 6000,
        mode: 'plain',
        focused: false,
        windowActive: false,
        patterns: [/approve/],
        screenText: () => 'approve this?',
      }),
    )
    expect(res.state.status).toBe('done')
    expect(res.state.unread).toBe(false)
    expect(res.notify).toBe(false)
  })

  test('a silent external command keeps the shell active until its process exits', () => {
    const s = onKey(initialStatus(0), 100, true)
    const active = onTick(s, makeCtx({ mode: 'plain', now: 12000, signal: 'working' }))
    expect(active.state.status).toBe('running')
    expect(onTick(active.state, makeCtx({ mode: 'plain', now: 13000, signal: 'unknown' })).state.status).toBe('done')
  })

  test('waiting status when agy mode and patterns match screenText', () => {
    let s = initialStatus(0)
    s = onKey(s, 0, true)
    s = onOutput(s, 3000)
    const res = onTick(
      s,
      makeCtx({
        now: 6000,
        mode: 'agy',
        focused: false,
        windowActive: true,
        patterns: [/Choose a color/],
        screenText: () => 'Choose a color',
      }),
    )
    expect(res.state.status).toBe('waiting')
    expect(res.state.unread).toBe(true)
    expect(res.notify).toBe(true)
  })

  test('onTick when already done or waiting returns state unchanged and notify false', () => {
    let s = initialStatus(0)
    s = onKey(s, 0, true)
    s = onOutput(s, 500)
    const first = onTick(
      s,
      makeCtx({
        now: 3500,
        mode: 'agy',
        focused: false,
        windowActive: true,
        patterns: [/Allow/],
        screenText: () => 'Allow?',
      }),
    )
    expect(first.state.status).toBe('waiting')

    let calls = 0
    const second = onTick(
      first.state,
      makeCtx({
        now: 6000,
        mode: 'agy',
        focused: false,
        windowActive: true,
        patterns: [/Allow/],
        screenText: () => {
          calls += 1
          return 'Allow?'
        },
      }),
    )
    expect(second.state).toBe(first.state)
    expect(second.notify).toBe(false)
    expect(calls).toBe(0)
  })

  test('screenText called only on transition', () => {
    let calls = 0
    const screenText = () => {
      calls += 1
      return 'finished'
    }

    let s = initialStatus(0)
    s = onOutput(s, 0)

    // Ticks before T_QUIET (3), at T_QUIET (1), and after transition (6) = 10 ticks
    const times = [500, 1500, 2999, 3000, 3500, 4000, 4500, 5000, 5500, 6000]
    for (const now of times) {
      s = onTick(
        s,
        makeCtx({
          now,
          mode: 'agy',
          patterns: [/waiting for approval/],
          screenText,
        }),
      ).state
    }
    expect(s.status).toBe('done')
    expect(calls).toBe(1)
  })

  test('10000 outputs stay running', () => {
    let s = initialStatus(0)
    for (let i = 1; i <= 10000; i += 1) {
      s = onOutput(s, i * 10)
    }
    expect(s.status).toBe('running')
    expect(s.lastOutput).toBe(100000)
  })

  test('clearUnread clears unread flag', () => {
    let s = initialStatus(0)
    s = onKey(s, 0, true)
    s = onOutput(s, 3000)
    s = onTick(s, makeCtx({ now: 6000, focused: false, windowActive: true })).state
    expect(s.unread).toBe(true)

    const cleared = clearUnread(s)
    expect(cleared.unread).toBe(false)
    expect(clearUnread(cleared)).toBe(cleared)
  })
})

describe('titleSummary', () => {
  test('returns superTer when empty or no unread', () => {
    expect(titleSummary([])).toBe('superTer')
    expect(
      titleSummary([
        { status: 'done', unread: false },
        { status: 'waiting', unread: false },
        { status: 'running', unread: false },
      ]),
    ).toBe('superTer')
  })

  test('summarizes unread done and waiting panes and ignores read ones', () => {
    expect(
      titleSummary([
        { status: 'done', unread: true },
        { status: 'done', unread: true },
        { status: 'done', unread: false },
        { status: 'waiting', unread: true },
        { status: 'waiting', unread: false },
        { status: 'running', unread: false },
      ]),
    ).toBe('superTer — 2 完成 · 1 等待')
  })

  test('omits zero counts', () => {
    expect(titleSummary([{ status: 'done', unread: true }])).toBe('superTer — 1 完成')
    expect(titleSummary([{ status: 'waiting', unread: true }])).toBe('superTer — 1 等待')
  })
})
