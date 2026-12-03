export type PaneStatus = 'running' | 'done' | 'waiting'

export type StatusState = {
  status: PaneStatus
  lastOutput: number
  lastKey: number
  runStart: number
  armed: boolean
  unread: boolean
}

export type TickCtx = {
  now: number
  mode: 'agy' | 'plain'
  focused: boolean
  windowActive: boolean
  screenText: () => string
  patterns?: RegExp[]
}

export const T_QUIET = 3000
export const T_ECHO = 300
export const MIN_ALERT_RUN = 3000
export const WAIT_PATTERNS: RegExp[] = []
export const STATUS_ENABLED = true

/** Create initial pane status state starting in the running state. */
export function initialStatus(now: number): StatusState {
  return {
    status: 'running',
    lastOutput: now,
    lastKey: -Infinity,
    runStart: now,
    armed: false,
    unread: false,
  }
}

/** Update status on terminal output, ignoring echoes within T_ECHO of a keypress. */
export function onOutput(s: StatusState, now: number): StatusState {
  if (now - s.lastKey < T_ECHO) {
    return s
  }
  if (s.status !== 'running') {
    return { ...s, status: 'running', lastOutput: now, runStart: now }
  }
  return { ...s, lastOutput: now }
}

/** Record user key input and arm notifications after the first Enter key. */
export function onKey(s: StatusState, now: number, isEnter: boolean): StatusState {
  return {
    ...s,
    lastKey: now,
    armed: s.armed || isEnter,
  }
}

/** Advance status on periodic tick and report whether an unread alert fired. */
export function onTick(s: StatusState, ctx: TickCtx): { state: StatusState; notify: boolean } {
  if (s.status !== 'running' || ctx.now - s.lastOutput < T_QUIET) {
    return { state: s, notify: false }
  }

  const patterns = ctx.patterns ?? WAIT_PATTERNS
  let nextStatus: PaneStatus = 'done'
  if (patterns.length > 0 && ctx.mode === 'agy') {
    const text = ctx.screenText()
    if (patterns.some((pattern) => pattern.test(text))) {
      nextStatus = 'waiting'
    }
  }

  const notify =
    s.armed &&
    ctx.mode === 'agy' &&
    s.lastOutput - s.runStart >= MIN_ALERT_RUN &&
    (!ctx.focused || !ctx.windowActive)

  return {
    state: {
      ...s,
      status: nextStatus,
      unread: s.unread || notify,
    },
    notify,
  }
}

/** Clear the unread flag on a pane status state. */
export function clearUnread(s: StatusState): StatusState {
  if (!s.unread) {
    return s
  }
  return { ...s, unread: false }
}

/** Format the window title summary for unread done and waiting panes. */
export function titleSummary(states: { status: PaneStatus; unread: boolean }[]): string {
  let done = 0
  let waiting = 0
  for (const s of states) {
    if (!s.unread) continue
    if (s.status === 'done') done += 1
    else if (s.status === 'waiting') waiting += 1
  }

  const parts: string[] = []
  if (done > 0) parts.push(`${done} 完成`)
  if (waiting > 0) parts.push(`${waiting} 等待`)
  return parts.length === 0 ? 'superTer' : `superTer — ${parts.join(' · ')}`
}
