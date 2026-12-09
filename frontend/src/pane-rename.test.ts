import { describe, expect, it } from 'vitest'
import { applyRemoteRename, finishInlineRename, type RenameSyncState } from './pane-rename'

describe('pane-rename state reconciliation', () => {
  it('updates name and requests render when not editing', () => {
    const initial: RenameSyncState = { currentName: 'superTer', editing: false }
    const res = applyRemoteRename(initial, '对话标题自动总结')
    expect(res.state).toEqual({ currentName: '对话标题自动总结', editing: false })
    expect(res.shouldRender).toBe(true)

    expect(applyRemoteRename(res.state, '对话标题自动总结').shouldRender).toBe(false)
    expect(applyRemoteRename(res.state, '   ').shouldRender).toBe(false)
  })

  it('buffers remote rename without rendering while inline rename input is active', () => {
    const editing: RenameSyncState = { currentName: 'superTer', editing: true }
    const res = applyRemoteRename(editing, '自动新标题')
    expect(res.state).toEqual({ currentName: '自动新标题', editing: true })
    expect(res.shouldRender).toBe(false)
  })

  it('reveals buffered remote auto-title when user cancels inline rename with Esc', () => {
    const editing: RenameSyncState = { currentName: 'superTer', editing: true }
    const afterRemote = applyRemoteRename(editing, '自动新标题').state
    const cancelled = finishInlineRename(afterRemote, '未保存草稿', false)
    expect(cancelled.state).toEqual({ currentName: '自动新标题', editing: false })
    expect(cancelled.commitName).toBeNull()
    expect(cancelled.shouldRender).toBe(true)
  })

  it('commits manual name when user confirms inline rename with Enter', () => {
    const editing: RenameSyncState = { currentName: 'superTer', editing: true }
    const afterRemote = applyRemoteRename(editing, '自动新标题').state
    const saved = finishInlineRename(afterRemote, '  手动名  ', true)
    expect(saved.state).toEqual({ currentName: '手动名', editing: false })
    expect(saved.commitName).toBe('手动名')
    expect(saved.shouldRender).toBe(true)
  })

  it('commits explicit user draft if remote name changed during editing', () => {
    const editing: RenameSyncState = { currentName: 'superTer', editing: true }
    const afterRemote = applyRemoteRename(editing, '自动新标题').state
    const saved = finishInlineRename(afterRemote, 'superTer', true)
    expect(saved.state).toEqual({ currentName: 'superTer', editing: false })
    expect(saved.commitName).toBe('superTer')
    expect(saved.shouldRender).toBe(true)
  })

  it('does not commit when saving empty or unchanged name', () => {
    const editing: RenameSyncState = { currentName: '手动名', editing: true }
    const unchanged = finishInlineRename(editing, '手动名', true)
    expect(unchanged.commitName).toBeNull()
    expect(unchanged.state).toEqual({ currentName: '手动名', editing: false })
    expect(unchanged.shouldRender).toBe(true)

    const empty = finishInlineRename(editing, '   ', true)
    expect(empty.commitName).toBeNull()
    expect(empty.state).toEqual({ currentName: '手动名', editing: false })
    expect(empty.shouldRender).toBe(true)
  })
})
