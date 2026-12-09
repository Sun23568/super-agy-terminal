import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { MAX_CLIPBOARD_IMAGE_BYTES } from './clipboard-paste'
import { MAX_COMPOSER_ATTACHMENTS } from './composer-model'

class FakeClassList {
  private set = new Set<string>()
  constructor(private onChange: (v: string) => void) {}
  setFromString(v: string) {
    this.set = new Set(v.split(/\s+/).filter(Boolean))
  }
  add(...tokens: string[]) {
    for (const t of tokens) this.set.add(t)
    this.onChange([...this.set].join(' '))
  }
  remove(...tokens: string[]) {
    for (const t of tokens) this.set.delete(t)
    this.onChange([...this.set].join(' '))
  }
  contains(token: string) {
    return this.set.has(token)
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
  title = ''
  src = ''
  alt = ''
  type = ''
  spellcheck = true
  readOnly = false
  disabled = false
  tabIndex = 0
  onclick: ((e: any) => void) | null = null
  private listeners = new Map<string, Array<(e: any) => void>>()

  constructor(tag: string, private doc: FakeDocument) {
    this.tagName = tag.toUpperCase()
    this.classList = new FakeClassList((v) => {
      this._className = v
    })
  }

  get className() {
    return this._className
  }
  set className(v: string) {
    this._className = v
    this.classList.setFromString(v)
  }

  append(...nodes: FakeElement[]) {
    for (const n of nodes) {
      n.parent = this
      this.children.push(n)
    }
  }

  replaceChildren(...nodes: FakeElement[]) {
    for (const c of this.children) c.parent = null
    this.children = []
    this.append(...nodes)
  }

  setAttribute(k: string, v: string) {
    this.attrs.set(k, v)
  }

  addEventListener(type: string, fn: (e: any) => void) {
    const arr = this.listeners.get(type) ?? []
    arr.push(fn)
    this.listeners.set(type, arr)
  }

  dispatchEvent(e: any) {
    const arr = this.listeners.get(e.type) ?? []
    for (const fn of arr) fn(e)
  }

  focus() {
    this.doc.activeElement = this
  }

  setSelectionRange(_s: number, _e: number) {}

  querySelectorAll(cls: string): FakeElement[] {
    const token = cls.replace(/^\./, '')
    const out: FakeElement[] = []
    const walk = (el: FakeElement) => {
      if (el.classList.contains(token)) out.push(el)
      for (const c of el.children) walk(c)
    }
    walk(this)
    return out
  }
}

class FakeDocument {
  activeElement: FakeElement | null = null
  createElement(tag: string) {
    return new FakeElement(tag, this)
  }
}

async function flush() {
  await Promise.resolve()
  await Promise.resolve()
  await new Promise((r) => setTimeout(r, 0))
}

describe('Composer clipboard images', () => {
  let doc: FakeDocument
  let saveClipboardImage: ReturnType<typeof vi.fn>
  let saveSnippets: ReturnType<typeof vi.fn>
  let listSnippets: ReturnType<typeof vi.fn>
  let createObjectURL: ReturnType<typeof vi.fn>
  let revokeObjectURL: ReturnType<typeof vi.fn>
  let urlSeq = 0

  beforeEach(() => {
    doc = new FakeDocument()
    urlSeq = 0
    saveClipboardImage = vi.fn(async () => ({
      winPath: `C:\\clip\\clip-${urlSeq}.png`,
      wslPath: `/mnt/c/clip/clip-${urlSeq}.png`,
      size: 4,
    }))
    saveSnippets = vi.fn(async () => {})
    listSnippets = vi.fn(async () => [])
    createObjectURL = vi.fn(() => `blob:preview-${++urlSeq}`)
    revokeObjectURL = vi.fn()

    vi.stubGlobal('document', doc)
    vi.stubGlobal('window', {
      innerHeight: 900,
      addEventListener: vi.fn(),
      go: {
        main: {
          App: {
            SaveClipboardImage: saveClipboardImage,
            SaveSnippets: saveSnippets,
            ListSnippets: listSnippets,
          },
        },
      },
    })
    vi.spyOn(URL, 'createObjectURL').mockImplementation(createObjectURL as any)
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(revokeObjectURL as any)
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    vi.resetModules()
  })

  async function setupComposer(sendImpl = vi.fn(async () => true)) {
    const { Composer } = await import('./composer')
    const toast = vi.fn()
    const composer = new Composer({
      rectOf: () => ({ left: 0, width: 600, bottom: 800, height: 500 } as DOMRect),
      send: sendImpl,
      toast,
      onOpen: vi.fn(),
      onClose: vi.fn(),
    })
    const root = composer.el as unknown as FakeElement
    const input = root.querySelectorAll('.composer-input')[0]
    const strip = root.querySelectorAll('.composer-attachments')[0]
    return { composer, root, input, strip, toast, send: sendImpl }
  }

  function makePasteEvent(text: string, blob: Blob | null, mime = 'image/png') {
    const preventDefault = vi.fn()
    return {
      type: 'paste',
      preventDefault,
      clipboardData: {
        getData: (t: string) => (t === 'text/plain' ? text : ''),
        items: blob ? [{ kind: 'file', type: mime, getAsFile: () => blob }] : [],
      },
    }
  }

  test('pastes image into attachment strip, preserves draft across hide/show, and revokes on remove', async () => {
    const { composer, input, strip } = await setupComposer()
    composer.show('p1')
    expect(strip.classList.contains('hidden')).toBe(true)

    const ev = makePasteEvent('', new Blob([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], { type: 'image/png' }))
    input.dispatchEvent(ev)
    await flush()

    expect(ev.preventDefault).toHaveBeenCalledTimes(1)
    expect(saveClipboardImage).toHaveBeenCalledTimes(1)
    expect(strip.classList.contains('hidden')).toBe(false)
    expect(strip.querySelectorAll('.composer-chip')).toHaveLength(1)

    // Hide and reopen preserves draft text and attachment without revoking URL.
    input.value = 'see image'
    composer.hide()
    expect(revokeObjectURL).not.toHaveBeenCalled()
    composer.show('p1')
    expect(input.value).toBe('see image')
    expect(strip.querySelectorAll('.composer-chip')).toHaveLength(1)

    // Remove button revokes URL and refocuses textarea.
    const removeBtn = strip.querySelectorAll('.composer-chip-remove')[0]
    removeBtn.onclick?.({ stopPropagation: vi.fn() })
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:preview-1')
    expect(strip.classList.contains('hidden')).toBe(true)
    expect(doc.activeElement).toBe(input)
  })

  test('leaves native text paste alone when clipboard has non-empty text/plain', async () => {
    const { composer, input } = await setupComposer()
    composer.show('p1')

    const ev = makePasteEvent('Excel cell', new Blob([new Uint8Array([1, 2])], { type: 'image/png' }))
    input.dispatchEvent(ev)
    await flush()

    expect(ev.preventDefault).not.toHaveBeenCalled()
    expect(saveClipboardImage).not.toHaveBeenCalled()
  })

  test('enforces 20 MB limit and 10 attachment cap', async () => {
    const { composer, input, toast } = await setupComposer()
    composer.show('p1')

    const huge = { size: MAX_CLIPBOARD_IMAGE_BYTES + 1, type: 'image/png' } as Blob
    input.dispatchEvent(makePasteEvent('', huge))
    await flush()
    expect(toast).toHaveBeenCalledWith('图片超过 20 MB 上限，未粘贴')
    expect(saveClipboardImage).not.toHaveBeenCalled()

    for (let i = 0; i < MAX_COMPOSER_ATTACHMENTS; i++) {
      input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([1, 2])], { type: 'image/png' })))
      await flush()
    }
    expect(saveClipboardImage).toHaveBeenCalledTimes(MAX_COMPOSER_ATTACHMENTS)

    input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([1, 2])], { type: 'image/png' })))
    await flush()
    expect(saveClipboardImage).toHaveBeenCalledTimes(MAX_COMPOSER_ATTACHMENTS)
    expect(toast).toHaveBeenCalledWith('单次最多附加 10 张图片')
  })

  test('allows image-only submit, retains draft on failure, revokes on success, and guards saveAsSnippet', async () => {
    let shouldFail = true
    const send = vi.fn(async () => {
      if (shouldFail) throw new Error('pipe down')
      return true
    })
    const { composer, root, input, strip, toast } = await setupComposer(send)
    composer.show('p1')

    input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([1, 2])], { type: 'image/png' })))
    await flush()

    // Save as snippet with image-only shows specific message.
    const buttons = root.querySelectorAll('.dir-picker-btn')
    const saveSnippetBtn = buttons.find((b) => b.textContent === '存为指令')!
    saveSnippetBtn.onclick?.({})
    await flush()
    expect(toast).toHaveBeenCalledWith('仅支持将文字内容存为指令')
    expect(saveSnippets).not.toHaveBeenCalled()

    // Submit with Ctrl+Enter fails -> retains attachment & does not revoke URL.
    input.dispatchEvent({
      type: 'keydown',
      key: 'Enter',
      ctrlKey: true,
      shiftKey: false,
      altKey: false,
      isComposing: false,
      preventDefault: vi.fn(),
      stopPropagation: vi.fn(),
    })
    await flush()
    expect(send).toHaveBeenCalledTimes(1)
    expect(strip.querySelectorAll('.composer-chip')).toHaveLength(1)
    expect(revokeObjectURL).not.toHaveBeenCalled()

    // Retry succeeds -> revokes URL, clears draft, closes composer.
    shouldFail = false
    input.dispatchEvent({
      type: 'keydown',
      key: 'Enter',
      ctrlKey: true,
      shiftKey: false,
      altKey: false,
      isComposing: false,
      preventDefault: vi.fn(),
      stopPropagation: vi.fn(),
    })
    await flush()
    expect(send).toHaveBeenCalledTimes(2)
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:preview-1')
    expect(composer.open).toBe(false)
  })

  test('revokes preview URLs on paneClosed and blocks paste/remove while sending', async () => {
    let resolveSend!: (ok: boolean) => void
    const send = vi.fn(
      () =>
        new Promise<boolean>((r) => {
          resolveSend = r
        }),
    )
    const { composer, input, strip } = await setupComposer(send)
    composer.show('p1')
    input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([1, 2])], { type: 'image/png' })))
    await flush()
    expect(saveClipboardImage).toHaveBeenCalledTimes(1)

    // Start sending
    input.dispatchEvent({
      type: 'keydown',
      key: 'Enter',
      ctrlKey: true,
      shiftKey: false,
      altKey: false,
      isComposing: false,
      preventDefault: vi.fn(),
      stopPropagation: vi.fn(),
    })
    // Paste during sending is ignored
    input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([3, 4])], { type: 'image/png' })))
    await flush()
    expect(saveClipboardImage).toHaveBeenCalledTimes(1)

    // Remove click during sending is ignored
    strip.querySelectorAll('.composer-chip-remove')[0].onclick?.({ stopPropagation: vi.fn() })
    expect(strip.querySelectorAll('.composer-chip')).toHaveLength(1)

    resolveSend(true)
    await flush()
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:preview-1')

    // Separate pane draft closed -> revokes preview URL.
    composer.show('p2')
    input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([5, 6])], { type: 'image/png' })))
    await flush()
    composer.hide()
    composer.paneClosed('p2')
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:preview-2')
  })

  test('blocks hide() while sending and does not restore draft if paneClosed races with rejected send', async () => {
    let rejectSend!: (err: Error) => void
    const send = vi.fn(
      () =>
        new Promise<boolean>((_r, rej) => {
          rejectSend = rej
        }),
    )
    const { composer, input, strip } = await setupComposer(send)
    composer.show('p1')
    input.value = 'hello'
    input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([1, 2])], { type: 'image/png' })))
    await flush()

    // Trigger submit (stays pending).
    input.dispatchEvent({
      type: 'keydown',
      key: 'Enter',
      ctrlKey: true,
      shiftKey: false,
      altKey: false,
      isComposing: false,
      preventDefault: vi.fn(),
      stopPropagation: vi.fn(),
    })

    // hide() while sending must be ignored so modal cannot leak read-only state to another pane.
    composer.hide()
    expect(composer.open).toBe(true)
    expect(composer.paneId).toBe('p1')

    // Pane exits while send is in flight, then send rejects.
    composer.paneClosed('p1')
    expect(composer.open).toBe(false)
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:preview-1')

    rejectSend(new Error('no such pane'))
    await flush()

    // Reopening on p1 must not revive the closed pane's draft or revoked preview URL.
    composer.show('p1')
    expect(input.value).toBe('')
    expect(strip.querySelectorAll('.composer-chip')).toHaveLength(0)
  })

  test('tracks pendingPastes to guard rapid Ctrl+Enter and enforce attachment cap upfront', async () => {
    const resolvers: Array<(v: { winPath: string; wslPath: string; size: number }) => void> = []
    saveClipboardImage.mockImplementation(
      () =>
        new Promise((res) => {
          resolvers.push(res)
        }),
    )
    const send = vi.fn(async () => true)
    const { composer, input, strip, toast } = await setupComposer(send)
    composer.show('p1')
    input.value = 'check screenshot'

    // Start pasting a large image (IPC still pending).
    input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([1, 2])], { type: 'image/png' })))
    await flush()
    expect(saveClipboardImage).toHaveBeenCalledTimes(1)

    // Rapid Ctrl+Enter while image save is in flight must not send text-only and drop the image.
    input.dispatchEvent({
      type: 'keydown',
      key: 'Enter',
      ctrlKey: true,
      shiftKey: false,
      altKey: false,
      isComposing: false,
      preventDefault: vi.fn(),
      stopPropagation: vi.fn(),
    })
    await flush()
    expect(send).not.toHaveBeenCalled()
    expect(toast).toHaveBeenCalledWith('图片正在保存，请稍候')

    // Fire 10 more rapid pastes while the first is still pending -> total allowed in-flight is MAX_COMPOSER_ATTACHMENTS (10).
    for (let i = 0; i < MAX_COMPOSER_ATTACHMENTS; i++) {
      input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([1, 2])], { type: 'image/png' })))
    }
    await flush()
    expect(saveClipboardImage).toHaveBeenCalledTimes(MAX_COMPOSER_ATTACHMENTS)
    expect(toast).toHaveBeenCalledWith(`单次最多附加 ${MAX_COMPOSER_ATTACHMENTS} 张图片`)

    // Resolve all pending saves; attachment strip shows 10 items and submit now succeeds.
    resolvers.forEach((resolve, idx) =>
      resolve({ winPath: `C:\\clip\\c-${idx}.png`, wslPath: `/mnt/c/clip/c-${idx}.png`, size: 2 }),
    )
    await flush()
    expect(strip.querySelectorAll('.composer-chip')).toHaveLength(MAX_COMPOSER_ATTACHMENTS)

    input.dispatchEvent({
      type: 'keydown',
      key: 'Enter',
      ctrlKey: true,
      shiftKey: false,
      altKey: false,
      isComposing: false,
      preventDefault: vi.fn(),
      stopPropagation: vi.fn(),
    })
    await flush()
    expect(send).toHaveBeenCalledTimes(1)
  })

  test('clear wipes text, revokes attachments, drops saved draft, and discards stale in-flight paste', async () => {
    let resolvePending!: (v: { winPath: string; wslPath: string; size: number }) => void
    saveClipboardImage
      .mockImplementationOnce(async () => ({ winPath: 'C:\\clip\\a.png', wslPath: '/mnt/c/clip/a.png', size: 4 }))
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolvePending = resolve
          }),
      )

    const { composer, input, strip } = await setupComposer()
    composer.show('p1')
    input.value = '一段输错的话\n第二行'
    input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([1, 2])], { type: 'image/png' })))
    await flush()
    expect(strip.querySelectorAll('.composer-chip')).toHaveLength(1)

    // Start a second async paste that is still pending when clear() runs.
    input.dispatchEvent(makePasteEvent('', new Blob([new Uint8Array([3, 4])], { type: 'image/png' })))
    await flush()
    composer.clear()

    expect(input.value).toBe('')
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:preview-1')
    expect(strip.classList.contains('hidden')).toBe(true)
    expect(doc.activeElement).toBe(input)

    // Late resolution of pre-clear paste must not re-attach an image.
    resolvePending({ winPath: 'C:\\clip\\late.png', wslPath: '/mnt/c/clip/late.png', size: 4 })
    await flush()
    expect(strip.querySelectorAll('.composer-chip')).toHaveLength(0)

    // Reopening the pane must stay empty (draft removed).
    composer.hide()
    composer.show('p1')
    expect(input.value).toBe('')
    expect(strip.querySelectorAll('.composer-chip')).toHaveLength(0)
  })
})
