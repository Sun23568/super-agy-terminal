import { describe, expect, test } from 'vitest'
import {
  normalizeTerminalMode,
  plainResumeToast,
  plainTerminalLabel,
  terminalBadge,
  terminalModeLabel,
  terminalTooltip,
} from './terminal-mode'

describe('terminal-mode helpers', () => {
  test('normalizes known modes and defaults empty/legacy values to wsl', () => {
    expect(normalizeTerminalMode('powershell')).toBe('powershell')
    expect(normalizeTerminalMode('PS')).toBe('powershell')
    expect(normalizeTerminalMode('pwsh')).toBe('powershell')
    expect(normalizeTerminalMode('wsl')).toBe('wsl')
    expect(normalizeTerminalMode('macos')).toBe('macos')
    expect(normalizeTerminalMode('')).toBe('wsl')
    expect(normalizeTerminalMode(undefined)).toBe('wsl')
  })

  test('returns badges, labels, and plain resume messages per mode', () => {
    expect(terminalBadge('powershell')).toBe('PS')
    expect(terminalBadge('wsl')).toBe('WSL')
    expect(terminalBadge(undefined)).toBe('WSL')
    expect(plainTerminalLabel('powershell')).toBe('普通 PowerShell')
    expect(plainTerminalLabel('wsl')).toBe('干净 cmd')
    expect(terminalModeLabel('powershell')).toBe('PowerShell')
    expect(plainResumeToast('powershell')).toContain('普通 PowerShell')
    expect(plainResumeToast('wsl')).toContain('普通 cmd')
  })

  test('formats tooltip with detected shell filename when backend info is present', () => {
    const backends = [
      {
        kind: 'powershell' as const,
        label: 'PowerShell',
        badge: 'PS',
        plainLabel: 'PowerShell',
        supported: true,
        available: true,
        agyReady: true,
        shellPath: 'C:\\Program Files\\PowerShell\\7\\pwsh.exe',
        agyPath: 'C:\\Users\\u\\AppData\\Local\\agy\\bin\\agy.exe',
      },
    ]
    expect(terminalTooltip('powershell', backends)).toBe('PowerShell (pwsh.exe)')
    expect(terminalTooltip('wsl', backends)).toBe('WSL (AgentDeck) 模式')
  })
})
