import type { TerminalBackendInfo, TerminalMode } from './api'

/** Normalizes a terminal mode string; empty/unknown legacy values default to 'wsl'. */
export function normalizeTerminalMode(raw?: string | null): TerminalMode {
  switch ((raw ?? '').trim().toLowerCase()) {
    case 'powershell':
    case 'ps':
    case 'pwsh':
      return 'powershell'
    case 'macos':
    case 'darwin':
      return 'macos'
    case 'wsl':
    default:
      return 'wsl'
  }
}

/** Short badge shown on pane titlebars and history items. */
export function terminalBadge(mode?: string | null): string {
  switch (normalizeTerminalMode(mode)) {
    case 'powershell':
      return 'PS'
    case 'macos':
      return 'macOS'
    default:
      return 'WSL'
  }
}

/** Display label for a plain (non-agy) shell pane of the given terminal mode. */
export function plainTerminalLabel(mode?: string | null): string {
  switch (normalizeTerminalMode(mode)) {
    case 'powershell':
      return '普通 PowerShell'
    case 'macos':
      return '普通终端'
    default:
      return '干净 cmd'
  }
}

/** Display label for the terminal mode itself. */
export function terminalModeLabel(mode?: string | null): string {
  switch (normalizeTerminalMode(mode)) {
    case 'powershell':
      return 'PowerShell'
    case 'macos':
      return 'macOS'
    default:
      return 'WSL'
  }
}

/** Toast message shown when attempting Ctrl+Shift+R on a plain shell pane. */
export function plainResumeToast(mode?: string | null): string {
  switch (normalizeTerminalMode(mode)) {
    case 'powershell':
      return '当前为普通 PowerShell 格子，无需重进对话'
    case 'macos':
      return '当前为普通终端格子，无需重进对话'
    default:
      return '当前为普通 cmd 格子，无需重进对话'
  }
}

/** Builds a descriptive tooltip for a pane's terminal mode badge using backend runtime info. */
export function terminalTooltip(mode?: string | null, backends?: readonly TerminalBackendInfo[]): string {
  const norm = normalizeTerminalMode(mode)
  const info = backends?.find((b) => b.kind === norm)
  if (!info) {
    return norm === 'powershell' ? 'Windows 原生 PowerShell 模式' : norm === 'macos' ? 'macOS 终端模式' : 'WSL (AgentDeck) 模式'
  }
  const shellName = info.shellPath ? info.shellPath.split(/[\\/]/).pop() : ''
  return shellName ? `${info.label} (${shellName})` : info.label
}
