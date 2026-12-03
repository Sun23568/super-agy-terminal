import type { Snippet } from './api'

/** Case-insensitive substring match on title and text; an empty query returns the whole list. */
export function filterSnippets(list: Snippet[], q: string): Snippet[] {
  const needle = q.trim().toLowerCase()
  if (!needle) return list.slice()
  return list.filter((s) => s.title.toLowerCase().includes(needle) || s.text.toLowerCase().includes(needle))
}

/** Clamps a selection index into [0, len-1]; returns -1 when the list is empty. */
export function clampIndex(i: number, len: number): number {
  if (len <= 0) return -1
  return Math.min(Math.max(i, 0), len - 1)
}

/** Default title for a snippet saved from free text: first line, up to 20 characters. */
export function titleFromText(text: string): string {
  const first = text.trim().split(/\r?\n/)[0] ?? ''
  return Array.from(first.trim()).slice(0, 20).join('')
}
