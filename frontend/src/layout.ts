export type Leaf = { kind: 'leaf'; paneId: string }
export type Split = { kind: 'split'; dir: 'row' | 'col'; ratio: number; a: Node; b: Node }
export type Node = Leaf | Split
export type Side = 'left' | 'right' | 'top' | 'bottom'
export type Dir = 'left' | 'right' | 'up' | 'down'
export type Path = ('a' | 'b')[]

const leaf = (paneId: string): Leaf => ({ kind: 'leaf', paneId })

/** Split targetId, placing newId after it (right for row, below for col). */
export function splitPane(root: Node | null, targetId: string | null, newId: string, dir: 'row' | 'col'): Node {
  if (!root) return leaf(newId)
  const target = targetId && leaves(root).includes(targetId) ? targetId : leaves(root).slice(-1)[0]
  return replaceLeaf(root, target, (l) => ({ kind: 'split', dir, ratio: 0.5, a: l, b: leaf(newId) }))
}

function replaceLeaf(n: Node, id: string, f: (l: Leaf) => Node): Node {
  if (n.kind === 'leaf') return n.paneId === id ? f(n) : n
  return { ...n, a: replaceLeaf(n.a, id, f), b: replaceLeaf(n.b, id, f) }
}

export function removePane(root: Node, id: string): Node | null {
  if (root.kind === 'leaf') return root.paneId === id ? null : root
  const a = removePane(root.a, id)
  const b = removePane(root.b, id)
  if (!a) return b
  if (!b) return a
  return { ...root, a, b }
}

export function movePane(root: Node, srcId: string, dstId: string, side: Side): Node {
  if (srcId === dstId) return root
  const without = removePane(root, srcId)
  if (!without || !leaves(without).includes(dstId)) return root
  const src = leaf(srcId)
  return replaceLeaf(without, dstId, (dst) => {
    const dir = side === 'left' || side === 'right' ? 'row' : 'col'
    const first = side === 'left' || side === 'top'
    return { kind: 'split', dir, ratio: 0.5, a: first ? src : dst, b: first ? dst : src }
  })
}

export function setRatio(root: Node, path: Path, ratio: number): Node {
  if (root.kind === 'leaf') return root
  if (path.length === 0) return { ...root, ratio: Math.min(0.9, Math.max(0.1, ratio)) }
  const [h, ...rest] = path
  return { ...root, [h]: setRatio(root[h], rest, ratio) }
}

export function leaves(root: Node | null): string[] {
  if (!root) return []
  if (root.kind === 'leaf') return [root.paneId]
  return [...leaves(root.a), ...leaves(root.b)]
}

export type Rect = { x: number; y: number; w: number; h: number }

// A row uses equal widths even when the last row has fewer panes.
function join(nodes: Node[], dir: Split['dir']): Node {
  if (nodes.length === 1) return nodes[0]
  const mid = Math.ceil(nodes.length / 2)
  return {
    kind: 'split', dir, ratio: mid / nodes.length,
    a: join(nodes.slice(0, mid), dir),
    b: join(nodes.slice(mid), dir),
  }
}

export function balance(ids: string[], width: number, height: number): Node | null {
  if (!ids.length) return null
  // Favor readable terminal widths and avoid a long strip of short panes.
  let rows = 1
  let best = 0
  for (let count = 1; count <= ids.length; count++) {
    const columns = Math.ceil(ids.length / count)
    const score = Math.min(width / columns / 320, height / count / 200)
    if (score > best) {
      best = score
      rows = count
    }
  }
  const lines: Node[] = []
  let start = 0
  for (let i = 0; i < rows; i++) {
    const end = start + Math.ceil((ids.length - start) / (rows - i))
    lines.push(join(ids.slice(start, end).map(leaf), 'row'))
    start = end
  }
  return join(lines, 'col')
}

/** Honor an explicit split when it fits. For manual layouts only subdivide one pane. */
export function insertPane(root: Node | null, id: string, width: number, height: number,
  manual: boolean, target: string | null, dir: Split['dir'] | 'auto'): Node {
  if (!root) return leaf(id)
  const sizes = rects(root, { x: 0, y: 0, w: width, h: height })
  const current = target && sizes.get(target)
  if (current && dir !== 'auto' && (dir === 'row' ? current.w >= 644 : current.h >= 404)) {
    return splitPane(root, target, id, dir)
  }
  if (!manual) return balance([...sizes.keys(), id], width, height)!
  let best = -1
  let nextDir: Split['dir'] = 'row'
  for (const [paneId, size] of sizes) {
    const cols = size.w / 320
    const rows = size.h / 200
    const score = Math.min(Math.max(cols, rows) / 2, cols, rows)
    if (score > best) {
      best = score
      target = paneId
      nextDir = cols >= rows ? 'row' : 'col'
    }
  }
  return splitPane(root, target, id, nextDir)
}

export function rects(root: Node | null, r: Rect = { x: 0, y: 0, w: 1, h: 1 }, out = new Map<string, Rect>()): Map<string, Rect> {
  if (!root) return out
  if (root.kind === 'leaf') {
    out.set(root.paneId, r)
    return out
  }
  if (root.dir === 'row') {
    const wa = r.w * root.ratio
    rects(root.a, { ...r, w: wa }, out)
    rects(root.b, { ...r, x: r.x + wa, w: r.w - wa }, out)
  } else {
    const ha = r.h * root.ratio
    rects(root.a, { ...r, h: ha }, out)
    rects(root.b, { ...r, y: r.y + ha, h: r.h - ha }, out)
  }
  return out
}

export function neighbor(root: Node, id: string, dir: Dir): string | null {
  const all = rects(root)
  const c = all.get(id)
  if (!c) return null
  const eps = 1e-9
  let best: string | null = null
  let bestScore = Infinity
  for (const [pid, r] of all) {
    if (pid === id) continue
    let gap: number, overlap: number
    if (dir === 'left' || dir === 'right') {
      gap = dir === 'right' ? r.x - (c.x + c.w) : c.x - (r.x + r.w)
      overlap = Math.min(c.y + c.h, r.y + r.h) - Math.max(c.y, r.y)
    } else {
      gap = dir === 'down' ? r.y - (c.y + c.h) : c.y - (r.y + r.h)
      overlap = Math.min(c.x + c.w, r.x + r.w) - Math.max(c.x, r.x)
    }
    if (gap < -eps || overlap <= eps) continue
    const score = gap * 1000 - overlap
    if (score < bestScore) {
      bestScore = score
      best = pid
    }
  }
  return best
}
