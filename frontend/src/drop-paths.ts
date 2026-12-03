const SAFE_POSIX_PATH_RE = /^[A-Za-z0-9/._\-~+@:]+$/
const WSL_AGENTDECK_RE = /^\\\\(?:wsl\.localhost|wsl\$)\\agentdeck(?:[\\/](.*))?$/i
const WIN_DRIVE_RE = /^([A-Za-z]):(?:[\\/](.*))?$/
const CMD_QUOTE_RE = /[ &^%()!;,=]/

function quotePosix(path: string): string {
  if (SAFE_POSIX_PATH_RE.test(path)) return path
  return `'${path.replace(/'/g, "'\\''")}'`
}

function normalizeSubpath(raw: string | undefined): string {
  return (raw ?? '').replace(/\\/g, '/').replace(/\/+$/, '')
}

function formatAgyPath(winPath: string): string {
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

function formatPlainPath(winPath: string): string {
  return CMD_QUOTE_RE.test(winPath) ? `"${winPath}"` : winPath
}

/** Formats dropped Windows file paths for pasting into an agy (WSL) or plain (cmd) pane. */
export function formatDropped(paths: string[], mode: 'agy' | 'plain'): string {
  if (paths.length === 0) return ''
  const formatter = mode === 'agy' ? formatAgyPath : formatPlainPath
  return `${paths.map(formatter).join(' ')} `
}
