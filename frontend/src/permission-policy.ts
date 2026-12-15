export type PermissionPolicy = 'auto' | 'allow_all' | 'ask' | 'deny'

export type PanePermissionPolicyPayload = {
  id: string
  policy: PermissionPolicy
}

export type PermissionPolicyMeta = {
  value: PermissionPolicy
  shortLabel: string
  label: string
  description: string
  badgeClass: string
}

export const PERMISSION_POLICIES: readonly PermissionPolicyMeta[] = [
  {
    value: 'auto',
    shortLabel: '自动',
    label: '自动 (Auto)',
    description: '保持 agy 当前默认权限判定',
    badgeClass: 'perm-auto',
  },
  {
    value: 'allow_all',
    shortLabel: '通过',
    label: '默认通过',
    description: '全量免确认（含高风险，切换时原地重进对话）',
    badgeClass: 'perm-allow',
  },
  {
    value: 'ask',
    shortLabel: '询问',
    label: '询问',
    description: '敏感操作弹窗确认（沿用始终允许）',
    badgeClass: 'perm-ask',
  },
  {
    value: 'deny',
    shortLabel: '拒绝',
    label: '默认不通过',
    description: '只读保护，拒绝命令、写入与外联',
    badgeClass: 'perm-deny',
  },
] as const

export function normalizePermissionPolicy(raw?: string | null): PermissionPolicy {
  const s = (raw ?? '').trim().toLowerCase()
  if (s === 'allow_all' || s === 'ask' || s === 'deny' || s === 'auto') return s
  return 'auto'
}

export function permissionPolicyMeta(raw?: string | null): PermissionPolicyMeta {
  const policy = normalizePermissionPolicy(raw)
  return PERMISSION_POLICIES.find((p) => p.value === policy) ?? PERMISSION_POLICIES[0]
}

export function nextPermissionPolicy(current?: string | null): PermissionPolicy {
  const cur = normalizePermissionPolicy(current)
  const idx = PERMISSION_POLICIES.findIndex((p) => p.value === cur)
  return PERMISSION_POLICIES[(idx + 1) % PERMISSION_POLICIES.length].value
}

export type PermissionButtonDisplay = {
  visible: boolean
  policy: PermissionPolicy
  text: string
  title: string
  badgeClass: string
}

export function formatPermissionButton(mode: 'agy' | 'plain', raw?: string | null): PermissionButtonDisplay {
  const meta = permissionPolicyMeta(raw)
  if (mode !== 'agy') {
    return {
      visible: false,
      policy: meta.value,
      text: '',
      title: '',
      badgeClass: meta.badgeClass,
    }
  }
  return {
    visible: true,
    policy: meta.value,
    text: `权限:${meta.shortLabel}`,
    title: `权限标准：${meta.label}\n${meta.description}\n点击切换（Ctrl+Shift+M 循环切换）`,
    badgeClass: meta.badgeClass,
  }
}

export function handlePermissionMenuKey(key: string): { block: boolean; close: boolean } {
  return { block: true, close: key === 'Escape' }
}

export function policyRequiresRestart(prev?: string | null, next?: string | null): boolean {
  const a = normalizePermissionPolicy(prev)
  const b = normalizePermissionPolicy(next)
  return a !== b && (a === 'allow_all' || b === 'allow_all')
}
