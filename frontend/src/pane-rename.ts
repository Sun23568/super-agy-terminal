export type RenameSyncState = {
  currentName: string
  editing: boolean
}

export function applyRemoteRename(
  state: RenameSyncState,
  nextName: string,
): { state: RenameSyncState; shouldRender: boolean } {
  const trimmed = nextName.trim()
  if (!trimmed || trimmed === state.currentName) {
    return { state, shouldRender: false }
  }
  const next: RenameSyncState = { currentName: trimmed, editing: state.editing }
  return { state: next, shouldRender: !state.editing }
}

export function finishInlineRename(
  state: RenameSyncState,
  draft: string,
  save: boolean,
): { state: RenameSyncState; commitName: string | null; shouldRender: boolean } {
  const trimmed = draft.trim()
  if (save && trimmed && trimmed !== state.currentName) {
    return {
      state: { currentName: trimmed, editing: false },
      commitName: trimmed,
      shouldRender: true,
    }
  }
  return {
    state: { currentName: state.currentName, editing: false },
    commitName: null,
    shouldRender: true,
  }
}
