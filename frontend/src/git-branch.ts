import type { PaneStatus } from './status'

export type PaneGitPayload = {
  id: string
  branch: string
  worktree?: string
  isWorktree?: boolean
  manual?: boolean
  hasWorktrees?: boolean
}

export type GitWorktreeItem = {
  path: string
  gitDir: string
  branch: string
  isMain: boolean
  isStartup: boolean
  active: boolean
}

export type GitWorktreeList = {
  mode: 'auto' | 'manual'
  activeGitDir: string
  startupGitDir: string
  canAuto: boolean
  items: GitWorktreeItem[]
}

export type BranchDisplay = {
  visible: boolean
  text: string
  title: string
  clickable: boolean
  isWorktree: boolean
  manual: boolean
}

/** Formats pane:git event payload into titlebar badge text, tooltip, and interactive flags. */
export function formatBranchDisplay(payload: PaneGitPayload): BranchDisplay {
  const branch = (payload.branch ?? '').trim()
  if (!branch) {
    return {
      visible: false,
      text: '',
      title: '',
      clickable: false,
      isWorktree: false,
      manual: false,
    }
  }

  const worktree = (payload.worktree ?? '').trim()
  const isWorktree = Boolean(payload.isWorktree)
  const manual = Boolean(payload.manual)
  const hasWorktrees = Boolean(payload.hasWorktrees)
  const clickable = hasWorktrees || manual || isWorktree

  let title = branch
  if (worktree || hasWorktrees || manual || isWorktree) {
    const lines = [`分支：${branch}`]
    if (worktree) {
      lines.push(isWorktree ? `Worktree：${worktree}` : `目录：${worktree}`)
    }
    if (manual) {
      lines.push('手动锁定 · 点击切换跟踪目标')
    } else if (isWorktree) {
      lines.push('自动跟踪 · 点击切换跟踪目标')
    } else if (hasWorktrees) {
      lines.push('点击切换跟踪目标')
    }
    if (clickable) lines.push('此处仅设置标题栏显示的分支。更改工作目录请按 Ctrl+Shift+G。')
    title = lines.join('\n')
  }

  return {
    visible: true,
    text: manual ? `跟踪 · ⎇ ${branch}` : `⎇ ${branch}`,
    title,
    clickable,
    isWorktree,
    manual,
  }
}

/** Returns display label for a worktree dropdown entry. */
export function worktreeLabel(item: GitWorktreeItem): string {
  if (item.isMain) return '主目录'
  const cleaned = item.path.replace(/[\\/]+$/, '')
  const idx = Math.max(cleaned.lastIndexOf('/'), cleaned.lastIndexOf('\\'))
  const base = idx >= 0 ? cleaned.slice(idx + 1) : cleaned
  return base || item.path
}

/** Reports whether a pane status transition should trigger a fresh git branch check. */
export function shouldRefreshGitOnStatusTransition(prev: PaneStatus, next: PaneStatus): boolean {
  return (prev === 'running' || prev === 'quiet') && next !== 'running' && next !== 'quiet'
}

/** Handles keydown while the worktree menu is open, blocking terminal leakage. */
export function handleWorktreeMenuKey(key: string): { block: boolean; close: boolean } {
  return { block: true, close: key === 'Escape' }
}

type DraggableTarget = { draggable: boolean }
type ListenerHost = {
  addEventListener: (type: 'mouseup' | 'blur', listener: () => void) => void
  removeEventListener: (type: 'mouseup' | 'blur', listener: () => void) => void
}

/** Temporarily disables titlebar drag on mousedown so clicking the branch badge never starts a pane drag. */
export function suppressTitlebarDrag(bar: DraggableTarget, win: ListenerHost): void {
  bar.draggable = false
  const restore = () => {
    bar.draggable = true
    win.removeEventListener('mouseup', restore)
    win.removeEventListener('blur', restore)
  }
  win.addEventListener('mouseup', restore)
  win.addEventListener('blur', restore)
}
