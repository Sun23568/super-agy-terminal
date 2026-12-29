export type TerminalMode = 'powershell' | 'wsl' | 'macos'
export type TerminalBackendInfo = {
  kind: TerminalMode
  label: string
  badge: string
  plainLabel: string
  supported: boolean
  available: boolean
  agyReady: boolean
  shellPath: string
  agyPath: string
  unavailableReason?: string
  agyError?: string
}
export type TerminalConfig = {
  defaultMode: TerminalMode
  backends: TerminalBackendInfo[]
}
export type PaneInfo = {
  id: string
  name: string
  color: string
  dir: string
  convId: string
  mode: 'agy' | 'plain'
  permissionPolicy?: PermissionPolicy
  terminal?: TerminalMode
}
export type HistoryRecord = {
  key: string
  convId: string
  name: string
  color: string
  dir: string
  terminal?: TerminalMode
  paneId: string
  createdAt: string
  closedAt: string
}
export type RestoreResult = { pane: PaneInfo; focusExisting: boolean }
export type ChangeDirResult = { pane: PaneInfo; changed: boolean }
export type ResumeResult = { pane: PaneInfo; alreadyRunning: boolean }
export type PaneRestartedPayload = { pane: PaneInfo; reason: 'dir' | 'resume' | 'permission' }
export type PermissionPolicyResult = { policy: PermissionPolicy; restarted: boolean }
export type PaneAgyStatePayload = { id: string; state: 'running' | 'exited' }
export type PaneRenamedPayload = { id: string; name: string }
export type Mode = 'agy' | 'plain'
export type Snippet = { title: string; text: string }
export type FileOpenMode = 'vscode' | 'system'
export type FileOpenRule = { ext: string; mode: FileOpenMode }
export type FileOpenConfig = { defaultMode: FileOpenMode; dirMode: FileOpenMode; rules: FileOpenRule[] }
export type { GitWorktreeItem, GitWorktreeList, PaneGitPayload } from './git-branch'
import type { GitWorktreeList } from './git-branch'
export type { PanePermissionPolicyPayload, PermissionPolicy } from './permission-policy'
import type { PermissionPolicy } from './permission-policy'
export type SavedClipboardImage = { winPath: string; wslPath: string; size: number }
export type UsageBucket = {
  id: string
  name: string
  description: string
  window: string
  remainingFraction: number
  resetTime: string
}
export type UsageGroup = {
  name: string
  description: string
  buckets: UsageBucket[]
}
export type UsageReport = {
  description: string
  groups: UsageGroup[]
  rawText: string
  fetchedAt: string
}
export type UpdateStatus = {
  currentVersion: string
  latestVersion: string
  available: boolean
  skipped: boolean
  staged: boolean
  notes: string
  releaseUrl: string
  readOnlyDir?: boolean
}
export type UpdateProgress = {
  downloaded: number
  total: number
}
export type UpdateMeta = {
  version: string
  commit: string
  buildTime: string
  keyConfigured: boolean
  keyIds: string[]
  proxy: string
  skippedVersion: string
  releasesUrl: string
}

declare global {
  interface Window {
    go: any
    runtime: any
  }
}

const app = () => window.go.main.App

export const api = {
  enableCloseGuard: (): Promise<void> => app().EnableCloseGuard(),
  resolveClose: (approve: boolean): Promise<void> => app().ResolveClose(approve),
  paneTurnSignal: (id: string, startedAt: number): Promise<import('./status').TurnSignal> =>
    app().PaneTurnSignal(id, startedAt),
  createPane: (dir: string, mode: Mode, cols: number, rows: number): Promise<PaneInfo> => app().CreatePane(dir, mode, cols, rows),
  createPaneWithTerminal: (dir: string, mode: Mode, terminalMode: TerminalMode | '', cols: number, rows: number): Promise<PaneInfo> =>
    app().CreatePaneWithTerminal(dir, mode, terminalMode, cols, rows),
  getTerminalConfig: (): Promise<TerminalConfig> => app().GetTerminalConfig(),
  setDefaultTerminalMode: (mode: TerminalMode): Promise<TerminalConfig> => app().SetDefaultTerminalMode(mode),
  restoreFromHistory: (key: string, cols: number, rows: number): Promise<RestoreResult> => app().RestoreFromHistory(key, cols, rows),
  changePaneDir: (id: string, dir: string, cols: number, rows: number): Promise<ChangeDirResult> =>
    app().ChangePaneDir(id, dir, cols, rows),
  resumePane: (id: string, cols: number, rows: number, force: boolean): Promise<ResumeResult> =>
    app().ResumePane(id, cols, rows, force),
  writePane: (id: string, data: string): Promise<void> => app().WritePane(id, data),
  resizePane: (id: string, cols: number, rows: number): Promise<void> => app().ResizePane(id, cols, rows),
  closePane: (id: string): Promise<void> => app().ClosePane(id),
  renamePane: (id: string, name: string): Promise<void> => app().RenamePane(id, name),
  setPaneColor: (id: string, color: string): Promise<void> => app().SetPaneColor(id, color),
  setPanePermissionPolicy: (id: string, policy: PermissionPolicy, cols: number, rows: number): Promise<PermissionPolicyResult> =>
    app().SetPanePermissionPolicy(id, policy, cols, rows),
  listHistory: (query: string): Promise<HistoryRecord[]> => app().ListHistory(query),
  deleteHistory: (key: string): Promise<void> => app().DeleteHistory(key),
  deleteHistoryDir: (dir: string): Promise<number> => app().DeleteHistoryDir(dir),
  deleteHistoryBatch: (keys: string[]): Promise<number> => app().DeleteHistoryBatch(keys),
  pickDirectory: (): Promise<string> => app().PickDirectory(),
  listRecentDirs: (): Promise<string[]> => app().ListRecentDirs(),
  removeRecentDir: (dir: string): Promise<void> => app().RemoveRecentDir(dir),
  listSnippets: (): Promise<Snippet[]> => app().ListSnippets(),
  saveSnippets: (list: Snippet[]): Promise<void> => app().SaveSnippets(list),
  getFileOpenConfig: (): Promise<FileOpenConfig> => app().GetFileOpenConfig(),
  saveFileOpenConfig: (cfg: FileOpenConfig): Promise<FileOpenConfig> => app().SaveFileOpenConfig(cfg),
  resetFileOpenConfig: (): Promise<FileOpenConfig> => app().ResetFileOpenConfig(),
  validateDir: (dir: string): Promise<string> => app().ValidateDir(dir),
  palette: (): Promise<string[]> => app().Palette(),
  flashTaskbar: (): Promise<void> => app().FlashTaskbar(),
  refreshGit: (id: string): Promise<void> => app().RefreshGit(id),
  listGitWorktrees: (id: string): Promise<GitWorktreeList> => app().ListGitWorktrees(id),
  selectGitWorktree: (id: string, gitDir: string): Promise<void> => app().SelectGitWorktree(id, gitDir),
  resolvePaths: (paneId: string, candidates: string[]): Promise<string[]> => app().ResolvePaths(paneId, candidates),
  openInEditor: (path: string, line: number, col: number): Promise<void> => app().OpenInEditor(path, line, col),
  openExternalUrl: (url: string): Promise<void> => app().OpenExternalURL(url),
  saveClipboardImage: (mimeType: string, dataBase64: string): Promise<SavedClipboardImage> =>
    app().SaveClipboardImage(mimeType, dataBase64),
  getUsage: (id?: string): Promise<UsageReport> => id ? app().GetPaneUsage(id) : app().GetUsage(),
  appVersion: (): Promise<string> => app().AppVersion(),
  getUpdateMeta: (): Promise<UpdateMeta> => app().GetUpdateMeta(),
  checkUpdate: (manual: boolean): Promise<UpdateStatus> => app().CheckUpdate(manual),
  downloadUpdate: (): Promise<UpdateStatus> => app().DownloadUpdate(),
  applyUpdate: (): Promise<void> => app().ApplyUpdate(),
  skipUpdateVersion: (ver: string): Promise<void> => app().SkipUpdateVersion(ver),
  getUpdateProxy: (): Promise<string> => app().GetUpdateProxy(),
  setUpdateProxy: (proxy: string): Promise<void> => app().SetUpdateProxy(proxy),
}

export function onEvent<T>(name: string, cb: (payload: T) => void) {
  window.runtime.EventsOn(name, cb)
}

export function b64ToBytes(b64: string): Uint8Array {
  const s = atob(b64)
  const out = new Uint8Array(s.length)
  for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i)
  return out
}
