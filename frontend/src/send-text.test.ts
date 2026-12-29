import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { IMAGE_PASTE_GAP, SUBMIT_DELAY, sendPaneComposerMessage, sendPaneText, type SendTarget } from './send-text'
import { AGY_IMAGE_PASTE_SUFFIX } from './clipboard-paste'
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
    expect(s.lastOutput).toBe(1_000 + SUBMIT_DELAY)

    // Real agent output lasting >= MIN_ALERT_RUN followed by T_QUIET notifies when unfocused.
    s = onOutput(s, 1_000 + SUBMIT_DELAY + MIN_ALERT_RUN)
    const tick = onTick(s, {
      now: 1_000 + SUBMIT_DELAY + MIN_ALERT_RUN + T_QUIET,
      signal: 'answered',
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

describe('sendPaneComposerMessage', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(1_000)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  test('pastes each agy image sequentially with gap, then text, then Enter', async () => {
    const events: string[] = []
    const writePane = vi.fn(async (_id: string, data: string) => {
      events.push(`write:${JSON.stringify(data)}`)
    })
    const views = new Map<string, SendTarget>()
    const { target } = makeFakePane('p1', writePane, events)
    views.set('p1', target)

    const p = sendPaneComposerMessage(views, writePane, 'p1', 'agy', '看看这两张图', [
      { winPath: 'C:\\clip\\a.png', wslPath: '/mnt/c/clip/a.png' },
      { winPath: 'C:\\clip\\b.png', wslPath: '/mnt/c/clip/b.png' },
    ])

    expect(events).toEqual([
      `paste:/mnt/c/clip/a.png${AGY_IMAGE_PASTE_SUFFIX}`,
      'recordKey:false',
      `write:${JSON.stringify(`/mnt/c/clip/a.png${AGY_IMAGE_PASTE_SUFFIX}`)}`,
    ])

    await vi.advanceTimersByTimeAsync(IMAGE_PASTE_GAP)
    expect(events.filter((e) => e.startsWith('paste:'))).toEqual([
      `paste:/mnt/c/clip/a.png${AGY_IMAGE_PASTE_SUFFIX}`,
      `paste:/mnt/c/clip/b.png${AGY_IMAGE_PASTE_SUFFIX}`,
    ])

    await vi.advanceTimersByTimeAsync(IMAGE_PASTE_GAP)
    expect(events.filter((e) => e.startsWith('paste:'))).toEqual([
      `paste:/mnt/c/clip/a.png${AGY_IMAGE_PASTE_SUFFIX}`,
      `paste:/mnt/c/clip/b.png${AGY_IMAGE_PASTE_SUFFIX}`,
      'paste:看看这两张图',
    ])

    await vi.advanceTimersByTimeAsync(SUBMIT_DELAY)
    await expect(p).resolves.toBe(true)
    expect(events[events.length - 1]).toBe('write:"\\r"')
    expect(target.getStatus().armed).toBe(true)
  })

  test('sends agy image-only message without pasting empty text', async () => {
    const events: string[] = []
    const writePane = vi.fn(async (_id: string, data: string) => {
      events.push(`write:${JSON.stringify(data)}`)
    })
    const views = new Map<string, SendTarget>()
    const { target } = makeFakePane('p1', writePane, events)
    views.set('p1', target)

    const p = sendPaneComposerMessage(views, writePane, 'p1', 'agy', '', [
      { winPath: 'C:\\clip\\a.png', wslPath: '/mnt/c/clip/a.png' },
    ])

    await vi.advanceTimersByTimeAsync(SUBMIT_DELAY)
    await expect(p).resolves.toBe(true)
    expect(events.filter((e) => e.startsWith('paste:'))).toEqual([
      `paste:/mnt/c/clip/a.png${AGY_IMAGE_PASTE_SUFFIX}`,
    ])
    expect(events[events.length - 1]).toBe('write:"\\r"')
  })

  test('aborts remaining agy pastes and Enter if pane closes mid-sequence', async () => {
    const events: string[] = []
    const writePane = vi.fn(async (_id: string, data: string) => {
      events.push(`write:${JSON.stringify(data)}`)
    })
    const views = new Map<string, SendTarget>()
    const { target } = makeFakePane('p1', writePane, events)
    views.set('p1', target)

    const p = sendPaneComposerMessage(views, writePane, 'p1', 'agy', 'hi', [
      { winPath: 'C:\\clip\\a.png', wslPath: '/mnt/c/clip/a.png' },
      { winPath: 'C:\\clip\\b.png', wslPath: '/mnt/c/clip/b.png' },
    ])
    views.delete('p1')

    await vi.advanceTimersByTimeAsync(IMAGE_PASTE_GAP * 2 + SUBMIT_DELAY)
    await expect(p).resolves.toBe(false)
    expect(events.filter((e) => e.startsWith('paste:'))).toEqual([
      `paste:/mnt/c/clip/a.png${AGY_IMAGE_PASTE_SUFFIX}`,
    ])
    expect(events).not.toContain('write:"\\r"')
  })

  test('combines Windows paths and text for plain cmd pane', async () => {
    const events: string[] = []
    const writePane = vi.fn(async (_id: string, data: string) => {
      events.push(`write:${JSON.stringify(data)}`)
    })
    const views = new Map<string, SendTarget>()
    const { target } = makeFakePane('p1', writePane, events)
    views.set('p1', target)

    const p = sendPaneComposerMessage(views, writePane, 'p1', 'plain', '--flag', [
      { winPath: 'C:\\My Clip\\a.png', wslPath: '/mnt/c/My Clip/a.png' },
    ])

    await vi.advanceTimersByTimeAsync(SUBMIT_DELAY)
    await expect(p).resolves.toBe(true)
    expect(events.filter((e) => e.startsWith('paste:'))).toEqual(['paste:"C:\\My Clip\\a.png" --flag'])
    expect(events[events.length - 1]).toBe('write:"\\r"')
  })

  test('pastes native Windows paths for PowerShell agy pane without /mnt conversion', async () => {
    const events: string[] = []
    const writePane = vi.fn(async (_id: string, data: string) => {
      events.push(`write:${JSON.stringify(data)}`)
    })
    const views = new Map<string, SendTarget>()
    const { target } = makeFakePane('p1', writePane, events)
    views.set('p1', target)

    const p = sendPaneComposerMessage(
      views,
      writePane,
      'p1',
      'agy',
      '查看图片',
      [{ winPath: 'C:\\Users\\测试 用户\\clip-1.png', wslPath: '/mnt/c/Users/测试 用户/clip-1.png' }],
      'powershell',
    )

    await vi.advanceTimersByTimeAsync(IMAGE_PASTE_GAP + SUBMIT_DELAY)
    await expect(p).resolves.toBe(true)
    expect(events.filter((e) => e.startsWith('paste:'))).toEqual([
      'paste:"C:\\Users\\测试 用户\\clip-1.png"',
      'paste:查看图片',
    ])
    expect(events[events.length - 1]).toBe('write:"\\r"')
  })
})
