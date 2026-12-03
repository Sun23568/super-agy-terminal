import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { SUBMIT_DELAY, sendPaneText, type SendTarget } from './send-text'
import {
  MIN_ALERT_RUN,
  STATUS_ENABLED,
  T_ECHO,
  T_QUIET,
  initialStatus,
  onKey,
  onOutput,
  onTick,
  type StatusState,
} from './status'

function makeFakePane(
  id: string,
  writePane: (paneId: string, data: string) => Promise<void>,
  events: string[] = [],
) {
  let status: StatusState = initialStatus(Date.now())
  const recordKey = vi.fn((isEnter: boolean) => {
    events.push(`recordKey:${isEnter}`)
    if (STATUS_ENABLED) status = onKey(status, Date.now(), isEnter)
  })
  const paste = vi.fn((text: string) => {
    events.push(`paste:${text}`)
    // Mirror xterm onData triggered synchronously during term.paste(text):
    recordKey(text.includes('\r'))
    void writePane(id, text)
  })
  const target: SendTarget & { getStatus: () => StatusState; setStatus: (s: StatusState) => void } = {
    term: { paste },
    recordKey,
    getStatus: () => status,
    setStatus: (s: StatusState) => {
      status = s
    },
  }
  return { target, paste, recordKey }
}

describe('sendPaneText', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(1_000)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  test('arms status via recordKey(true) and updates lastKey right before writing Enter on submit', async () => {
    const events: string[] = []
    const writePane = vi.fn(async (_id: string, data: string) => {
      events.push(`write:${JSON.stringify(data)}`)
    })
    const views = new Map<string, SendTarget>()
    const { target } = makeFakePane('p1', writePane, events)
    views.set('p1', target)

    const p = sendPaneText(views, writePane, 'p1', 'run go test ./...', true)

    // Paste happened at t=1000 without '\r'; Enter not sent yet, so armed is still false.
    expect(target.getStatus().armed).toBe(false)
    expect(target.getStatus().lastKey).toBe(1_000)
    expect(writePane).toHaveBeenCalledTimes(1)
    expect(writePane).toHaveBeenCalledWith('p1', 'run go test ./...')

    await vi.advanceTimersByTimeAsync(SUBMIT_DELAY - 1)
    expect(target.getStatus().armed).toBe(false)
    expect(writePane).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(1)
    await expect(p).resolves.toBe(true)

    // recordKey(true) ran at t=1050 right before writePane('p1', '\r').
    expect(target.getStatus().armed).toBe(true)
    expect(target.getStatus().lastKey).toBe(1_000 + SUBMIT_DELAY)
    expect(events).toEqual([
      'paste:run go test ./...',
      'recordKey:false',
      'write:"run go test ./..."',
      'recordKey:true',
      'write:"\\r"',
    ])

    // Echo arriving at t=1320 (> 1000 + T_ECHO from paste, < 1050 + T_ECHO from Enter) is ignored.
    let s = onOutput(target.getStatus(), 1_000 + T_ECHO + 20)
    expect(s.lastOutput).toBe(1_000)

    // Real agent output lasting >= MIN_ALERT_RUN followed by T_QUIET notifies when unfocused.
    s = onOutput(s, 1_000 + MIN_ALERT_RUN)
    const tick = onTick(s, {
      now: 1_000 + MIN_ALERT_RUN + T_QUIET,
      mode: 'agy',
      focused: false,
      windowActive: true,
      screenText: () => '',
    })
    expect(tick.state.status).toBe('done')
    expect(tick.state.unread).toBe(true)
    expect(tick.notify).toBe(true)
  })

  test('pastes without arming or writing Enter when submit is false', async () => {
    const writePane = vi.fn(async () => {})
    const views = new Map<string, SendTarget>()
    const { target, recordKey } = makeFakePane('p1', writePane)
    views.set('p1', target)

    await expect(sendPaneText(views, writePane, 'p1', 'draft command', false)).resolves.toBe(true)
    expect(target.getStatus().armed).toBe(false)
    expect(recordKey).toHaveBeenCalledTimes(1)
    expect(recordKey).toHaveBeenCalledWith(false)
    expect(writePane).toHaveBeenCalledTimes(1)
    expect(writePane).toHaveBeenCalledWith('p1', 'draft command')
  })

  test('returns false when pane does not exist initially', async () => {
    const writePane = vi.fn(async () => {})
    const views = new Map<string, SendTarget>()

    await expect(sendPaneText(views, writePane, 'missing', 'hi', true)).resolves.toBe(false)
    expect(writePane).not.toHaveBeenCalled()
  })

  test('returns false without calling recordKey(true) or writePane when pane closes during SUBMIT_DELAY', async () => {
    const writePane = vi.fn(async () => {})
    const views = new Map<string, SendTarget>()
    const { target, recordKey } = makeFakePane('p1', writePane)
    views.set('p1', target)

    const p = sendPaneText(views, writePane, 'p1', 'run check', true)
    views.delete('p1')

    await vi.advanceTimersByTimeAsync(SUBMIT_DELAY)
    await expect(p).resolves.toBe(false)
    expect(recordKey).not.toHaveBeenCalledWith(true)
    expect(target.getStatus().armed).toBe(false)
    expect(writePane).toHaveBeenCalledTimes(1)
  })

  test('propagates writePane rejection on submit', async () => {
    const writePane = vi.fn(async (_id: string, data: string) => {
      if (data === '\r') throw new Error('broken pipe')
    })
    const views = new Map<string, SendTarget>()
    const { target } = makeFakePane('p1', writePane)
    views.set('p1', target)

    const p = sendPaneText(views, writePane, 'p1', 'hello', true)
    const assertion = expect(p).rejects.toThrow('broken pipe')
    await vi.advanceTimersByTimeAsync(SUBMIT_DELAY)
    await assertion
    expect(target.getStatus().armed).toBe(true)
  })
})
