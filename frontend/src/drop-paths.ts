import type { TerminalMode } from './api'

const SAFE_POSIX_PATH_RE = /^[A-Za-z0-9/._\-~+@:]+$/
const WSL_AGENTDECK_RE = /^\\\\(?:wsl\.localhost|wsl\$)\\agentdeck(?:[\\/](.*))?$/i
const WIN_DRIVE_RE = /^([A-Za-z]):(?:[\\/](.*))?$/
const CMD_QUOTE_RE = /[ &^%()!;,=]/
const POWERSHELL_QUOTE_RE = /[\s&|;()<>@#$,'"`{}[\]]/

function quotePosix(path: string): string {
  if (SAFE_POSIX_PATH_RE.test(path)) return path
  return `'${path.replace(/'/g, "'\\''")}'`
}

function normalizeSubpath(raw: string | undefined): string {
  return (raw ?? '').replace(/\\/g, '/').replace(/\/+$/, '')
}

function formatAgyWSLPath(winPath: string): string {
  const wslMatch = WSL_AGENTDECK_RE.exec(winPath)
  if (wslMatch) {
    const rest = normalizeSubpath(wslMatch[1])
    return quotePosix(rest ? `/${rest}` : '/')
  }

  // Keep non-AgentDeck UNC paths (other WSL distros, SMB shares) verbatim.
  if (winPath.startsWith('\\\\')) {
    return winPath
  }

  const driveMatch = WIN_DRIVE_RE.exec(winPath)
  if (driveMatch) {
    const drive = driveMatch[1].toLowerCase()
    const rest = normalizeSubpath(driveMatch[2])
    return quotePosix(rest ? `/mnt/${drive}/${rest}` : `/mnt/${drive}`)
  }

  return quotePosix(winPath.replace(/\\/g, '/'))
}

function formatPlainCmdPath(winPath: string): string {
  return CMD_QUOTE_RE.test(winPath) ? `"${winPath}"` : winPath
}

function formatPowerShellPlainPath(winPath: string): string {
  if (!POWERSHELL_QUOTE_RE.test(winPath)) return winPath
  return `'${winPath.replace(/'/g, "''")}'`
}

function formatPowerShellAgyPath(winPath: string): string {
  return CMD_QUOTE_RE.test(winPath) ? `"${winPath}"` : winPath
}

/**
 * Formats dropped file paths for pasting into a pane.
 * - WSL agy panes convert Windows paths to /mnt/<drive>/... or AgentDeck POSIX paths.
 * - PowerShell panes (both agy and plain) always keep native Windows paths with no /mnt conversion.
 * - WSL plain (cmd) panes keep Windows paths with cmd-compatible quoting.
 */
export function formatDropped(paths: string[], mode: 'agy' | 'plain', terminal: TerminalMode = 'wsl'): string {
  if (paths.length === 0) return ''
  let formatter: (p: string) => string
  if (terminal === 'powershell') {
    formatter = mode === 'agy' ? formatPowerShellAgyPath : formatPowerShellPlainPath
  } else if (terminal === 'macos') {
    formatter = quotePosix
  } else {
    formatter = mode === 'agy' ? formatAgyWSLPath : formatPlainCmdPath
  }
  return `${paths.map(formatter).join(' ')} `
}
