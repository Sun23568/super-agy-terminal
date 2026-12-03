import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import type { FileOpenConfig } from './api'
import styleCss from './style.css?raw'

type Deferred<T> = {
  promise: Promise<T>
  resolve: (v: T) => void
  reject: (err: unknown) => void
}

function deferred<T>(): Deferred<T> {
  let resolve!: (v: T) => void
  let reject!: (err: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

class FakeClassList {
  private set = new Set<string>()
  constructor(private onChange: (val: string) => void) {}
  setFromString(val: string) {
    this.set = new Set(val.split(/\s+/).filter(Boolean))
  }
  add(...tokens: string[]) {
    for (const t of tokens) this.set.add(t)
    this.sync()
  }
  remove(...tokens: string[]) {
    for (const t of tokens) this.set.delete(t)
    this.sync()
  }
  toggle(token: string, force?: boolean): boolean {
    const next = force !== undefined ? force : !this.set.has(token)
    if (next) this.set.add(token)
    else this.set.delete(token)
    this.sync()
    return next
  }
  contains(token: string): boolean {
    return this.set.has(token)
  }
  private sync() {
    this.onChange([...this.set].join(' '))
  }
}

class FakeElement {
  tagName: string
  parent: FakeElement | null = null
  children: FakeElement[] = []
  private _className = ''
  classList: FakeClassList
  style: Record<string, string> = {}
  attrs = new Map<string, string>()
  textContent = ''
  value = ''
  placeholder = ''
  type = ''
  disabled = false
  tabIndex = 0
  scrollTop = 0
  onclick: ((e: any) => void) | null = null
  private listeners = new Map<string, Array<(e: any) => void>>()

  constructor(tag: string, private doc: FakeDocument) {
    this.tagName = tag.toUpperCase()
    this.classList = new FakeClassList((v) => {
      this._className = v
    })
  }

  get className(): string {
    return this._className
  }
  set className(val: string) {
    this._className = val
    this.classList.setFromString(val)
  }
  set innerHTML(val: string) {
    this.detachChildren()
    this.textContent = val
    this.scrollTop = 0
  }

  private detachChildren() {
    for (const c of this.children) {
      if (this.doc.activeElement && c.contains(this.doc.activeElement)) {
        this.doc.activeElement = this.doc.body
      }
      c.parent = null
    }
    this.children = []
  }

  append(...nodes: FakeElement[]) {
    for (const n of nodes) {
      n.parent = this
      this.children.push(n)
    }
  }

  replaceChildren(...nodes: FakeElement[]) {
    this.detachChildren()
    // Real browsers clamp scrollTop to 0 when a scroll container's children are cleared.
    if (nodes.length === 0) this.scrollTop = 0
    this.append(...nodes)
  }

  setAttribute(k: string, v: string) {
    this.attrs.set(k, v)
  }
  getAttribute(k: string): string | null {
    return this.attrs.get(k) ?? null
  }

  addEventListener(type: string, fn: (e: any) => void) {
    const arr = this.listeners.get(type) ?? []
    arr.push(fn)
    this.listeners.set(type, arr)
  }

  click() {
    if (this.disabled) return
    this.onclick?.({})
  }

  focus() {
    this.doc.activeElement = this
  }

  contains(other: FakeElement | null): boolean {
    let cur = other
    while (cur) {
      if (cur === this) return true
      cur = cur.parent
    }
    return false
  }

  findAll(pred: (el: FakeElement) => boolean): FakeElement[] {
    const out: FakeElement[] = []
    const walk = (n: FakeElement) => {
      if (pred(n)) out.push(n)
      for (const c of n.children) walk(c)
    }
    walk(this)
    return out
  }
}

class FakeDocument {
  body: FakeElement
  activeElement: FakeElement
  constructor() {
    this.body = new FakeElement('body', this)
    this.activeElement = this.body
  }
  createElement(tag: string): FakeElement {
    return new FakeElement(tag, this)
  }
}

async function flushMicrotasks() {
  for (let i = 0; i < 6; i++) {
    await Promise.resolve()
  }
}

describe('FileOpenSettings modal behavior', () => {
  let doc: FakeDocument
  let mockGet: ReturnType<typeof vi.fn<() => Promise<FileOpenConfig>>>
  let mockSave: ReturnType<typeof vi.fn<(cfg: FileOpenConfig) => Promise<FileOpenConfig>>>
  let mockReset: ReturnType<typeof vi.fn<() => Promise<FileOpenConfig>>>

  beforeEach(() => {
    doc = new FakeDocument()
    ;(globalThis as any).document = doc
    mockGet = vi.fn<() => Promise<FileOpenConfig>>()
    mockSave = vi.fn<(cfg: FileOpenConfig) => Promise<FileOpenConfig>>()
    mockReset = vi.fn<() => Promise<FileOpenConfig>>()
    ;(globalThis as any).window = {
      go: {
        main: {
          App: {
            GetFileOpenConfig: () => mockGet(),
            SaveFileOpenConfig: (cfg: FileOpenConfig) => mockSave(cfg),
            ResetFileOpenConfig: () => mockReset(),
          },
        },
      },
    }
  })

  afterEach(() => {
    delete (globalThis as any).document
    delete (globalThis as any).window
  })

  test('right-aligns the close button in the modal header', async () => {
    const { FileOpenSettings } = await import('./file-open-settings')
    const modal = new FileOpenSettings(() => {}, () => {})
    const root = modal.el as unknown as FakeElement
    const closeBtn = root.findAll((el) => el.classList.contains('dir-picker-close'))[0]
    expect(closeBtn).toBeDefined()
    expect(closeBtn.style.marginLeft).toBe('auto')
  })

  test('preserves list scrollTop and keeps focus inside dialog when toggling or deleting a rule', async () => {
    const { FileOpenSettings } = await import('./file-open-settings')
    const initial: FileOpenConfig = {
      defaultMode: 'vscode',
      dirMode: 'vscode',
      rules: [
        { ext: 'xlsx', mode: 'system' },
        { ext: 'pdf', mode: 'system' },
        { ext: 'mp4', mode: 'system' },
      ],
    }
    mockGet.mockResolvedValue(initial)
    mockSave.mockImplementation(async (cfg: FileOpenConfig) => cfg)

    const modal = new FileOpenSettings(() => {}, () => {})
    const root = modal.el as unknown as FakeElement
    doc.body.append(root)
    modal.show()
    await flushMicrotasks()

    const dialog = root.findAll((el) => el.getAttribute('role') === 'dialog')[0]
    const listEl = root.findAll((el) => el.classList.contains('file-open-list'))[0]
    listEl.scrollTop = 140

    // Toggle .pdf to VS Code while focused on that button
    const rows = root.findAll((el) => el.classList.contains('file-open-rule-item'))
    const pdfVsBtn = rows[1].findAll((el) => el.tagName === 'BUTTON' && el.textContent === 'VS Code')[0]
    pdfVsBtn.focus()
    pdfVsBtn.click()
    expect(listEl.scrollTop).toBe(140)
    expect(dialog.contains(doc.activeElement)).toBe(true)

    await flushMicrotasks()
    expect(listEl.scrollTop).toBe(140)
    expect(dialog.contains(doc.activeElement)).toBe(true)

    // Delete .pdf row while focused on its Delete button
    const rowsAfterToggle = root.findAll((el) => el.classList.contains('file-open-rule-item'))
    const pdfDelBtn = rowsAfterToggle[1].findAll((el) => el.classList.contains('file-open-del'))[0]
    pdfDelBtn.focus()
    pdfDelBtn.click()
    expect(listEl.scrollTop).toBe(140)
    expect(dialog.contains(doc.activeElement)).toBe(true)

    await flushMicrotasks()
    expect(listEl.scrollTop).toBe(140)
    expect(dialog.contains(doc.activeElement)).toBe(true)
  })

  test('awaits pending saveChain on reopen, preserves C2 across rapid C1+C2 edits, and blocks edits during reset', async () => {
    const { FileOpenSettings } = await import('./file-open-settings')
    const base: FileOpenConfig = {
      defaultMode: 'vscode',
      dirMode: 'vscode',
      rules: [{ ext: 'xlsx', mode: 'system' }],
    }
    mockGet.mockResolvedValueOnce(base)

    const save1 = deferred<FileOpenConfig>()
    const save2 = deferred<FileOpenConfig>()
    mockSave
      .mockImplementationOnce(() => save1.promise)
      .mockImplementationOnce(() => save2.promise)

    const modal = new FileOpenSettings(() => {}, () => {})
    const root = modal.el as unknown as FakeElement
    modal.show()
    await flushMicrotasks()

    const basics = root.findAll((el) => el.classList.contains('file-open-row'))
    const defaultSysBtn = basics[0].findAll((el) => el.tagName === 'BUTTON' && el.textContent === '系统默认程序')[0]
    const dirSysBtn = basics[1].findAll((el) => el.tagName === 'BUTTON' && el.textContent === '资源管理器')[0]

    // Rapid edits: C1 (defaultMode=system) then C2 (dirMode=system) before C1 resolves.
    defaultSysBtn.click()
    dirSysBtn.click()

    // C1 resolves first: must NOT revert C2 (dirMode=system) in UI!
    save1.resolve({ defaultMode: 'system', dirMode: 'vscode', rules: [{ ext: 'xlsx', mode: 'system' }] })
    await flushMicrotasks()
    expect(dirSysBtn.classList.contains('active')).toBe(true)

    // Close and immediately reopen while C2 is still in flight: GetFileOpenConfig must NOT run before C2 settles.
    const latestFromServer: FileOpenConfig = {
      defaultMode: 'system',
      dirMode: 'system',
      rules: [{ ext: 'xlsx', mode: 'system' }],
    }
    mockGet.mockResolvedValueOnce(latestFromServer)
    modal.hide()
    modal.show()
    await flushMicrotasks()
    expect(mockGet).toHaveBeenCalledTimes(1)

    save2.resolve(latestFromServer)
    await flushMicrotasks()
    expect(mockGet).toHaveBeenCalledTimes(2)

    // While resetDefaults is in flight, controls are disabled so stale clicks cannot queue behind it.
    const resetDef = deferred<FileOpenConfig>()
    mockReset.mockImplementationOnce(() => resetDef.promise)
    const resetBtn = root.findAll((el) => el.tagName === 'BUTTON' && el.textContent === '恢复默认')[0]
    resetBtn.click()
    expect(defaultSysBtn.disabled).toBe(true)
    expect(resetBtn.disabled).toBe(true)

    resetDef.resolve(base)
    await flushMicrotasks()
    expect(defaultSysBtn.disabled).toBe(false)
    expect(resetBtn.disabled).toBe(false)
  })

  test('style.css does not force an oversized 180px list min-height that clips the footer at 500px viewport height', () => {
    expect(styleCss).not.toMatch(/\.file-open-list\s*\{[^}]*min-height:\s*180px/)
  })
})
