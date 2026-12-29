import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { leaves, splitPane } from './layout'
import { loadDraft, loadWorkspace, restoreLayout, saveDraft, saveLocal, sessionKey, snapshotPane } from './workspace'

const info = {
  id: 'old', convId: 'one', name: 'A', mode: 'agy', terminal: 'wsl', dir: 'D:/project',
  color: '#125', permissionPolicy: 'allow_all',
} as const

describe('工作区', () => {
  beforeEach(() => {
    const data = new Map<string, string>()
    vi.stubGlobal('localStorage', {
      getItem: (k: string) => data.get(k) ?? null,
      setItem: (k: string, v: string) => data.set(k, v),
      removeItem: (k: string) => data.delete(k),
    })
  })
  afterEach(() => { vi.unstubAllGlobals() })

  test('保存字号和会话，恢复时重新分配 ID 并收起失败的分支', () => {
    const root = splitPane(splitPane(null, null, 'old', 'row'), 'old', 'b', 'col')
    const a = snapshotPane(info, 16, sessionKey(info))
    const b = { ...a, id: 'b', convId: 'two', key: 'wsl:two' }
    saveLocal('saved', { root, panes: [a, b], focused: 'b', zoomed: null, manual: true, sidebar: false })
    const saved = loadWorkspace('saved')!
    expect(saved.panes[0].fontSize).toBe(16)
    expect(saved.panes[0]).not.toHaveProperty('permissionPolicy')
    expect(leaves(restoreLayout(saved.root, new Map([['old', 'new']])))).toEqual(['new'])
    expect(restoreLayout(saved.root, new Map())).toBeNull()
    saveLocal('saved', { root, panes: [a, a] })
    expect(loadWorkspace('saved')).toBeNull()
  })

  test('草稿跟随会话、隔离终端和无会话的窗格，去掉过期预览地址', () => {
    const key = sessionKey(info)
    saveDraft(key, {
      text: '多行\n草稿',
      attachments: [{ id: '1', name: 'a.png', size: 3, winPath: 'D:/a.png', wslPath: '/mnt/d/a.png', previewUrl: 'blob:old' }],
    })
    const draft = loadDraft(sessionKey({ ...info, id: 'new' }))
    expect(draft?.text).toBe('多行\n草稿')
    expect(draft?.attachments[0].previewUrl).toBe('')
    expect(loadDraft(sessionKey({ ...info, terminal: 'powershell' }))).toBeNull()
    expect(sessionKey({ ...info, convId: '' })).not.toBe(sessionKey({ ...info, convId: '', id: 'other' }))
    saveDraft(key, null)
    expect(loadDraft(key)).toBeNull()
  })
})
