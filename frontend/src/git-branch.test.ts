import { describe, expect, test } from 'vitest'
import {
  formatBranchDisplay,
  shouldRefreshGitOnStatusTransition,
  worktreeLabel,
  type GitWorktreeItem,
} from './git-branch'

describe('formatBranchDisplay', () => {
  test('hides badge when branch is empty or whitespace', () => {
    expect(formatBranchDisplay({ id: 'p1', branch: '   ' })).toEqual({
      visible: false,
      text: '',
      title: '',
      clickable: false,
      isWorktree: false,
      manual: false,
    })
  })

  test('renders plain main repo without linked worktrees as non-clickable', () => {
    const d = formatBranchDisplay({
      id: 'p1',
      branch: 'main',
      worktree: 'D:\\project\\superTer',
      isWorktree: false,
      manual: false,
      hasWorktrees: false,
    })
    expect(d.visible).toBe(true)
    expect(d.text).toBe('⎇ main')
    expect(d.clickable).toBe(false)
    expect(d.isWorktree).toBe(false)
    expect(d.manual).toBe(false)
    expect(d.title).toContain('分支：main')
    expect(d.title).toContain('D:\\project\\superTer')
  })

  test('renders auto-tracked linked worktree as clickable with mode and path tooltip', () => {
    const d = formatBranchDisplay({
      id: 'p1',
      branch: 'feat/a',
      worktree: 'D:\\project\\superTer\\.worktrees\\feat-a',
      isWorktree: true,
      manual: false,
      hasWorktrees: true,
    })
    expect(d.visible).toBe(true)
    expect(d.text).toBe('⎇ feat/a')
    expect(d.clickable).toBe(true)
    expect(d.isWorktree).toBe(true)
    expect(d.manual).toBe(false)
    expect(d.title).toContain('Worktree：D:\\project\\superTer\\.worktrees\\feat-a')
    expect(d.title).toContain('自动跟踪')
    expect(d.title).toContain('点击切换')
  })

  test('renders manual pinned mode with clickable indicator and manual tooltip', () => {
    const d = formatBranchDisplay({
      id: 'p1',
      branch: 'main',
      worktree: 'D:\\project\\superTer',
      isWorktree: false,
      manual: true,
      hasWorktrees: true,
    })
    expect(d.clickable).toBe(true)
    expect(d.manual).toBe(true)
    expect(d.title).toContain('手动锁定')
  })

  test('stays backward-compatible with legacy payload containing only id and branch', () => {
    const d = formatBranchDisplay({ id: 'p1', branch: 'main' })
    expect(d).toEqual({
      visible: true,
      text: '⎇ main',
      title: 'main',
      clickable: false,
      isWorktree: false,
      manual: false,
    })
  })
})

describe('worktreeLabel', () => {
  test('labels main worktree and extracts basename for linked worktrees across separators', () => {
    const mk = (overrides: Partial<GitWorktreeItem>): GitWorktreeItem => ({
      path: 'D:\\project\\superTer',
      gitDir: 'D:\\project\\superTer\\.git',
      branch: 'main',
      isMain: false,
      isStartup: false,
      active: false,
      ...overrides,
    })
    expect(worktreeLabel(mk({ isMain: true }))).toBe('主目录')
    expect(worktreeLabel(mk({ path: 'D:\\project\\superTer\\.worktrees\\feat-a\\' }))).toBe('feat-a')
    expect(worktreeLabel(mk({ path: '/mnt/d/project/superTer/.worktrees/feat-b/' }))).toBe('feat-b')
  })
})

describe('shouldRefreshGitOnStatusTransition', () => {
  test('triggers only when leaving running into done or waiting', () => {
    expect(shouldRefreshGitOnStatusTransition('running', 'done')).toBe(true)
    expect(shouldRefreshGitOnStatusTransition('running', 'waiting')).toBe(true)
    expect(shouldRefreshGitOnStatusTransition('done', 'running')).toBe(false)
    expect(shouldRefreshGitOnStatusTransition('waiting', 'running')).toBe(false)
    expect(shouldRefreshGitOnStatusTransition('running', 'running')).toBe(false)
    expect(shouldRefreshGitOnStatusTransition('done', 'done')).toBe(false)
  })
})
