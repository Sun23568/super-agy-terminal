export type UsageTone = 'ok' | 'warn' | 'low'

export function clampPercent(fraction: number): number {
  if (!Number.isFinite(fraction)) return 0
  return Math.max(0, Math.min(100, Math.round(fraction * 100)))
}

export function usageTone(percent: number): UsageTone {
  if (percent >= 50) return 'ok'
  if (percent >= 20) return 'warn'
  return 'low'
}

export function formatWindowLabel(bucket: { window: string; name: string }): string {
  const w = bucket.window.trim().toLowerCase()
  if (w === '5h') return '5 小时额度'
  if (w === 'weekly') return '每周额度'
  return bucket.name || bucket.window
}

function pad2(n: number): string {
  return n < 10 ? `0${n}` : String(n)
}

export function formatLocalDateTime(ms: number): string {
  const d = new Date(ms)
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

export function formatFetchedTime(fetchedAt: string): string {
  const ms = Date.parse(fetchedAt)
  if (!Number.isFinite(ms)) return ''
  const d = new Date(ms)
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

const MIN_VALID_RESET_MS = Date.parse('1971-01-01T00:00:00Z')

export function formatResetLabel(resetTime: string, remainingFraction: number, nowMs = Date.now()): string {
  const resetMs = Date.parse(resetTime)
  if (!Number.isFinite(resetMs) || resetMs <= MIN_VALID_RESET_MS) {
    return remainingFraction >= 0.999 ? '满额未消耗' : '待刷新'
  }
  const diffMs = resetMs - nowMs
  if (diffMs <= 0) return '即将重置'

  const totalMins = Math.floor(diffMs / 60_000)
  const days = Math.floor(totalMins / (60 * 24))
  const hours = Math.floor((totalMins % (60 * 24)) / 60)
  const mins = totalMins % 60

  let rel: string
  if (days > 0) {
    rel = hours > 0 ? `${days}天${hours}小时后重置` : `${days}天后重置`
  } else if (hours > 0) {
    rel = mins > 0 ? `${hours}小时${mins}分钟后重置` : `${hours}小时后重置`
  } else {
    rel = `${Math.max(1, mins)}分钟后重置`
  }
  return `${rel} · ${formatLocalDateTime(resetMs)}`
}
