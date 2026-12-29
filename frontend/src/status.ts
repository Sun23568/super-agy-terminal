export type PaneStatus = 'running' | 'done' | 'waiting' | 'approval' | 'failed' | 'exited' | 'quiet'
export type TurnSignal = 'working' | 'answered' | 'unknown'

export const STATUS_LABEL = {
  running: '进行中', done: '完成', waiting: '待回答', approval: '待审批',
  failed: '异常', exited: '已退出', quiet: '静默',
} as const

export function needsAttention(status: PaneStatus): boolean {
  return status === 'approval' || status === 'waiting' || status === 'failed' || status === 'exited'
}

export function statusLabel(s: StatusState): string {
  return !s.armed && s.status === 'done' ? '就绪' : STATUS_LABEL[s.status]
}

export function elapsed(s: StatusState, now: number): string {
  if (!s.armed || (s.status !== 'running' && s.status !== 'quiet')) return ''
  const seconds = Math.floor(Math.max(0, now - s.runStart) / 1000)
  return Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0')
}

export type StatusState = {
  status: PaneStatus
  lastOutput: number
  checkedOutput?: number
  checkedSignal?: TurnSignal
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
  signal?: TurnSignal
}

export const T_QUIET = 3000
export const T_ECHO = 300
export const MIN_ALERT_RUN = 3000
export const WAIT_PATTERNS = [
  /(?:waiting for (?:your )?(?:input|answer|response)|please (?:select|choose) (?:one|an option)|type your answer|press enter to (?:confirm|continue))/i,
  /(?:等待(?:你|您|用户)?(?:回答|回复|输入)|请(?:回答|选择一项|输入你的回答)|按回车键?继续)/,
  /[?？]\s*(?:\[[^\]]*\/[^\]]*\]|\(y\/n\))\s*$/i,
]
const APPROVAL = [
  /do you trust the contents of this project|yes, i trust this folder/i,
  /waiting for (?:your )?(?:approval|permission)|allow (?:once|always)|approve (?:once|this)|do you (?:want to )?allow/i,
  /(?:approve|allow|run (?:this )?command|proceed|continue)\??\s*[\[(]y\/n/i,
  /(?:等待|请求)(?:你|您|用户)?(?:批准|审批|授权)|是否允许|仅允许一次|允许本次|信任此文件夹/,
]
const FAILURE = /^(?:[✖✗×!⚠]\s*)?(?:fatal(?: error)?|error|request failed|authentication failed|quota exceeded|错误|请求失败|认证失败|额度已耗尽)(?:\s*[:：]|\s*$)/im
const BUSY = /(?:esc to (?:cancel|interrupt|stop)|press esc to abort|按\s*esc\s*(?:取消|中断|停止))/i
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
  if (s.status === 'exited' || (!needsAttention(s.status) && now - s.lastKey < T_ECHO)) {
    return s
  }
  if (s.status === 'done' && !s.armed) return { ...initialStatus(now), lastKey: s.lastKey }
  if (s.status === 'quiet') return { ...s, status: 'running', lastOutput: now }
  // Repaints of a prompt should not restart its timer or fire another unread alert.
  return { ...s, lastOutput: now }
}

/** Record user key input and arm notifications after the first Enter key. */
export function onKey(s: StatusState, now: number, isEnter: boolean): StatusState {
  if (!isEnter || s.status === 'exited') return { ...s, lastKey: now }
  return {
    ...initialStatus(now), lastKey: now, armed: true,
    runStart: s.armed && s.status === 'running' ? s.runStart : now,
  }
}

/** Advance status on periodic tick and report whether an unread alert fired. */
export function onTick(s: StatusState, ctx: TickCtx): { state: StatusState; notify: boolean } {
  const quietFor = ctx.now - s.lastOutput
  const sameOutput = s.checkedOutput === s.lastOutput && s.checkedSignal === ctx.signal
  const unconfirmed = s.armed && ctx.signal !== 'working' && ctx.signal !== 'answered'
  const timedOut = unconfirmed && quietFor >= T_QUIET + 5000
  if (s.status === 'exited' || quietFor < T_QUIET || (sameOutput && !(s.status === 'running' && timedOut))) {
    return { state: s, notify: false }
  }
  let nextStatus: PaneStatus = ctx.signal === 'working' ? 'running' : 'done'
  if (ctx.mode === 'agy') {
    const tail = ctx.screenText().trim().split(/\r?\n/).filter(line => line.trim()).slice(-6).join('\n')
    if (APPROVAL.some(pattern => pattern.test(tail))) nextStatus = 'approval'
    else if ((ctx.patterns ?? WAIT_PATTERNS).some(pattern => pattern.test(tail))) nextStatus = 'waiting'
    else if (FAILURE.test(tail)) nextStatus = 'failed'
    else if (BUSY.test(tail) || ctx.signal === 'working') nextStatus = 'running'
    else if (unconfirmed && s.status !== 'done') nextStatus = timedOut ? 'quiet' : 'running'
  }

  if (nextStatus === s.status && sameOutput) return { state: s, notify: false }
  const notify = nextStatus !== s.status && ctx.mode === 'agy' &&
    (!ctx.focused || !ctx.windowActive) &&
    (needsAttention(nextStatus) ||
      (nextStatus === 'done' && s.armed && s.lastOutput - s.runStart >= MIN_ALERT_RUN))
  return {
    state: {
      ...s, status: nextStatus, checkedOutput: s.lastOutput, checkedSignal: ctx.signal,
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
  let approval = 0
  let issues = 0
  for (const s of states) {
    if (!s.unread) continue
    if (s.status === 'done') done += 1
    else if (s.status === 'waiting') waiting += 1
    else if (s.status === 'approval') approval++
    else if (s.status === 'failed' || s.status === 'exited') issues++
  }

  const parts: string[] = []
  if (approval) parts.push(`${approval} 待审批`)
  if (issues) parts.push(`${issues} 异常或退出`)
  if (done > 0) parts.push(`${done} 完成`)
  if (waiting > 0) parts.push(`${waiting} 等待`)
  return parts.length === 0 ? 'superTer' : `superTer — ${parts.join(' · ')}`
}
