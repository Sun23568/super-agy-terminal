import { describe, expect, it } from 'vitest'
import {
  PERMISSION_POLICIES,
  formatPermissionButton,
  handlePermissionMenuKey,
  nextPermissionPolicy,
  normalizePermissionPolicy,
  permissionPolicyMeta,
  policyRequiresRestart,
} from './permission-policy'

describe('permission-policy', () => {
  it('normalizes unknown or empty values to auto', () => {
    expect(normalizePermissionPolicy(undefined)).toBe('auto')
    expect(normalizePermissionPolicy('')).toBe('auto')
    expect(normalizePermissionPolicy('unknown')).toBe('auto')
    expect(normalizePermissionPolicy(' ALLOW_ALL ')).toBe('allow_all')
    expect(normalizePermissionPolicy('ask')).toBe('ask')
    expect(normalizePermissionPolicy('deny')).toBe('deny')
  })

  it('cycles through all policies in order', () => {
    let cur = normalizePermissionPolicy('auto')
    const seen: string[] = [cur]
    for (let i = 0; i < PERMISSION_POLICIES.length; i++) {
      cur = nextPermissionPolicy(cur)
      seen.push(cur)
    }
    expect(seen).toEqual(['auto', 'allow_all', 'ask', 'deny', 'auto'])
  })

  it('formats button visibility and classes by pane mode and policy', () => {
    expect(formatPermissionButton('plain', 'deny').visible).toBe(false)

    const allow = formatPermissionButton('agy', 'allow_all')
    expect(allow.visible).toBe(true)
    expect(allow.text).toBe('权限:通过')
    expect(allow.badgeClass).toBe('perm-allow')
    expect(allow.title).toContain('默认通过')
    expect(allow.title).toContain('Ctrl+Shift+M')

    const deny = formatPermissionButton('agy', 'deny')
    expect(deny.text).toBe('权限:拒绝')
    expect(deny.badgeClass).toBe('perm-deny')

    expect(permissionPolicyMeta('ask').shortLabel).toBe('询问')
  })

  it('blocks keys while menu is open and closes on Escape', () => {
    expect(handlePermissionMenuKey('Escape')).toEqual({ block: true, close: true })
    expect(handlePermissionMenuKey('Enter')).toEqual({ block: true, close: false })
  })

  it('requires restart only when entering or leaving allow_all', () => {
    expect(policyRequiresRestart('auto', 'ask')).toBe(false)
    expect(policyRequiresRestart('ask', 'deny')).toBe(false)
    expect(policyRequiresRestart('allow_all', 'allow_all')).toBe(false)
    expect(policyRequiresRestart('auto', 'allow_all')).toBe(true)
    expect(policyRequiresRestart('allow_all', 'deny')).toBe(true)
  })
})
