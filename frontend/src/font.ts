export const FONT_MIN = 8
export const FONT_MAX = 32
export const FONT_DEFAULT = 14
export const WHEEL_STEP = 100

/** Clamps a font size to [FONT_MIN, FONT_MAX]. */
export function clampFont(n: number): number {
  if (!Number.isFinite(n)) return FONT_DEFAULT
  return Math.min(FONT_MAX, Math.max(FONT_MIN, Math.round(n)))
}

/**
 * Accumulates wheel deltaY and emits whole font-size steps per WHEEL_STEP.
 * Negative deltaY (wheel up) yields positive steps (zoom in).
 * Resets partial accumulation when scroll direction reverses.
 */
export function accumulateWheel(acc: number, deltaY: number): { acc: number; steps: number } {
  if (!Number.isFinite(deltaY) || deltaY === 0) return { acc: acc || 0, steps: 0 }
  const base = acc !== 0 && Math.sign(acc) !== Math.sign(deltaY) ? 0 : acc
  const total = base + deltaY
  const steps = -Math.trunc(total / WHEEL_STEP) || 0
  const rem = total % WHEEL_STEP || 0
  return { acc: rem, steps }
}

/** Normalizes WheelEvent deltaY across pixel (0), line (1), and page (2) modes. */
export function wheelDeltaPx(deltaY: number, deltaMode: number): number {
  if (deltaMode === 1) return deltaY * 34
  if (deltaMode === 2) return deltaY * WHEEL_STEP
  return deltaY
}
