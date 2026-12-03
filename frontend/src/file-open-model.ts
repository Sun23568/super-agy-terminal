import type { FileOpenMode, FileOpenRule } from './api'

export const SCRIPT_PROTECTED_EXTS: ReadonlySet<string> = new Set([
  'bat',
  'cmd',
  'ps1',
  'psm1',
  'psd1',
  'vbs',
  'vbe',
  'js',
  'jse',
  'wsf',
  'wsh',
  'hta',
  'reg',
  'sh',
])

export const EXECUTABLE_BLOCKED_EXTS: ReadonlySet<string> = new Set([
  'exe',
  'msi',
  'msp',
  'com',
  'scr',
  'pif',
  'cpl',
  'msc',
  'lnk',
  'url',
  'inf',
  'jar',
])

const VALID_EXT_RE = /^[a-z0-9]{1,16}$/
const SPLIT_RE = /[\s,，、;；]+/

function normalizeToken(raw: string): string {
  const trimmed = raw.trim()
  const stripped = trimmed.startsWith('.') ? trimmed.slice(1) : trimmed
  return stripped.toLowerCase()
}

export function isProtectedExt(ext: string): boolean {
  const norm = normalizeToken(ext)
  return SCRIPT_PROTECTED_EXTS.has(norm) || EXECUTABLE_BLOCKED_EXTS.has(norm)
}

export function parseExtInput(raw: string): { exts: string[]; invalid: string[] } {
  const tokens = raw.split(SPLIT_RE).filter((t) => t.length > 0)
  const exts: string[] = []
  const invalid: string[] = []
  const seen = new Set<string>()
  for (const token of tokens) {
    const norm = normalizeToken(token)
    if (!VALID_EXT_RE.test(norm)) {
      invalid.push(token)
      continue
    }
    if (!seen.has(norm)) {
      seen.add(norm)
      exts.push(norm)
    }
  }
  return { exts, invalid }
}

export function addRules(
  rules: FileOpenRule[],
  rawInput: string,
  mode: FileOpenMode,
): { rules: FileOpenRule[]; error: string | null } {
  const { exts, invalid } = parseExtInput(rawInput)
  if (invalid.length > 0) {
    return { rules, error: `后缀格式无效：${invalid.join('、')}` }
  }
  if (exts.length === 0) {
    return { rules, error: '请输入至少一个文件后缀' }
  }
  if (mode === 'system') {
    const blocked = exts.filter((ext) => isProtectedExt(ext))
    if (blocked.length > 0) {
      return {
        rules,
        error: `后缀 ${blocked.map((e) => '.' + e).join('、')} 受安全保护，无法设为系统默认程序`,
      }
    }
  }

  const next = rules.map((r) => ({ ...r }))
  const indexByExt = new Map<string, number>()
  for (let i = 0; i < next.length; i++) {
    indexByExt.set(next[i].ext, i)
  }
  for (const ext of exts) {
    const idx = indexByExt.get(ext)
    if (idx !== undefined) {
      next[idx] = { ext, mode }
    } else {
      indexByExt.set(ext, next.length)
      next.push({ ext, mode })
    }
  }
  return { rules: next, error: null }
}

export function setRuleMode(
  rules: FileOpenRule[],
  ext: string,
  mode: FileOpenMode,
): { rules: FileOpenRule[]; error: string | null } {
  const norm = normalizeToken(ext)
  if (mode === 'system' && isProtectedExt(norm)) {
    return { rules, error: `后缀 .${norm} 受安全保护，无法设为系统默认程序` }
  }
  return {
    rules: rules.map((r) => (r.ext === norm ? { ...r, mode } : { ...r })),
    error: null,
  }
}

export function removeRule(rules: FileOpenRule[], ext: string): FileOpenRule[] {
  const norm = normalizeToken(ext)
  return rules.filter((r) => r.ext !== norm).map((r) => ({ ...r }))
}

export function filterRules(rules: FileOpenRule[], query: string): FileOpenRule[] {
  const q = normalizeToken(query)
  if (!q) return rules.slice()
  return rules.filter((r) => r.ext.includes(q))
}
