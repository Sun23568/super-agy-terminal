import type { PaneInfo } from './api'
import type { ComposerDraft } from './composer-model'
import { leaves, type Node } from './layout'
import { normalizeTerminalMode } from './terminal-mode'

export type SavedPane = Omit<PaneInfo, 'permissionPolicy'> & { fontSize: number; key: string }
export type Workspace = {
  root: Node
  panes: SavedPane[]
  focused: string | null
  zoomed: string | null
  manual: boolean
  sidebar: boolean
}

export function sessionKey(info: Pick<PaneInfo, 'id' | 'convId' | 'terminal'>): string {
  return info.convId ? normalizeTerminalMode(info.terminal) + ':' + info.convId : 'pane:' + info.id
}

export function snapshotPane(info: PaneInfo, fontSize: number, key: string): SavedPane {
  const { id, name, color, dir, mode, terminal, convId } = info
  return { id, name, color, dir, mode, terminal, convId, key, fontSize }
}

// Restored terminals get new IDs. Collapse branches whose processes failed to start.
export function restoreLayout(node: Node, ids: ReadonlyMap<string, string>): Node | null {
  if (node.kind === 'leaf') {
    const paneId = ids.get(node.paneId)
    return paneId ? { kind: 'leaf', paneId } : null
  }
  const a = restoreLayout(node.a, ids)
  const b = restoreLayout(node.b, ids)
  if (!a || !b) return a ?? b
  return { ...node, a, b }
}

const prefix = 'superTer.v1.'

export function readLocal(key: string): unknown {
  try {
    return JSON.parse(localStorage.getItem(prefix + key) ?? 'null')
  } catch {
    return null
  }
}

export function saveLocal(key: string, value: unknown): boolean {
  try {
    if (value === null) localStorage.removeItem(prefix + key)
    else localStorage.setItem(prefix + key, JSON.stringify(value))
    return true
  } catch {
    return false
  }
}

function validNode(node: Node, depth = 0): boolean {
  if (!node || depth > 128) return false
  if (node.kind === 'leaf') return typeof node.paneId === 'string'
  return node.kind === 'split' && (node.dir === 'row' || node.dir === 'col') &&
    node.ratio > 0 && node.ratio < 1 && validNode(node.a, depth + 1) && validNode(node.b, depth + 1)
}

export function loadWorkspace(slot: 'previous' | 'saved'): Workspace | null {
  const data = readLocal(slot) as Workspace | null
  if (!data || !validNode(data.root) || !Array.isArray(data.panes)) return null
  const paneIds = leaves(data.root)
  const ids = new Set(paneIds)
  if (ids.size !== data.panes.length || ids.size !== paneIds.length) return null
  for (const p of data.panes) {
    if (!p || !ids.delete(p.id) || !['plain', 'agy'].includes(p.mode) ||
        ![p.key, p.dir, p.name, p.color, p.convId].every(v => typeof v === 'string')) return null
  }
  return data
}

export function saveDraft(key: string, draft: ComposerDraft | null): boolean {
  // Preview URLs belong to the current WebView. Attachment paths are durable until cache cleanup.
  return saveLocal('draft.' + key, draft && {
    text: draft.text, attachments: draft.attachments.map(att => ({ ...att, previewUrl: '' })),
  })
}

export function loadDraft(key: string): ComposerDraft | null {
  const saved = readLocal('draft.' + key) as ComposerDraft | null
  if (!saved || typeof saved.text !== 'string' || !Array.isArray(saved.attachments)) return null
  if (saved.attachments.some(a => !a || typeof a.winPath !== 'string' || typeof a.wslPath !== 'string')) return null
  return saved
}
