/**
 * A drop's picture, drawn from its address (design-system.md, Drop pictures). Nothing is stored or
 * fetched: the address seeds a deterministic random that picks one of four variations, a colour mood
 * and its shades, and lays out a handful of shapes, some softly filled and some in thin line. The
 * design prototype (design/dropshelf-dashboard.html, dropPicture) is the same algorithm, drawing the
 * same random numbers in the same order, so a drop looks the same in both.
 */

export type Variant = 'scatter' | 'overlap' | 'loops' | 'single'

/** Paint names a palette slot: 0 deep, 1 main, 2 second, 3 tint, 4 card, 5 accent. */
export type Paint = { fill: number } | { stroke: number }

export type PictureShape = {
  el: 'circle' | 'rect' | 'path' | 'polygon'
  attrs: Record<string, string | number>
  paint: Paint
  opacity?: number
  /** drift is how far the shape moves on hover: a few pixels outward and a degree or two of turn. */
  drift: { dx: number; dy: number; rot: number }
}

export type Picture = {
  variant: Variant
  /** light and dark are the six slots after the soft strength, one set per theme. */
  light: string[]
  dark: string[]
  shapes: PictureShape[]
}

export const W = 320
export const H = 200

const T = { 100: '#CCFBF1', 300: '#5EEAD4', 500: '#14B8A6', 600: '#0D9488', 800: '#115E59', 900: '#134E5A' }
const I = { 100: '#ECE5FE', 300: '#C8B0FE', 500: '#A571FC', 600: '#894BE1', 800: '#5C2E9D', 900: '#41206F' }
const S = { 100: '#F1F5F9', 200: '#E2E8F0', 400: '#94A3B8', 600: '#475569', 800: '#1E293B' }
const CARD_LIGHT = '#FFFFFF'
const CARD_DARK = '#162033'

/** rng is a small seeded random: FNV-1a over the seed, then mulberry32. */
export function rng(seed: string): () => number {
  let h = 2166136261
  for (const c of seed) h = Math.imul(h ^ c.charCodeAt(0), 16777619)
  return () => {
    h += 0x6d2b79f5
    let t = h
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/** mixHex blends a toward b: t = 0 is a, t = 1 is b. */
export function mixHex(a: string, b: string, t: number): string {
  const pa = parseInt(a.slice(1), 16)
  const pb = parseInt(b.slice(1), 16)
  const ch = (sh: number) => Math.round(((pa >> sh) & 255) * (1 - t) + ((pb >> sh) & 255) * t)
  return '#' + [ch(16), ch(8), ch(0)].map((v) => v.toString(16).padStart(2, '0')).join('').toUpperCase()
}

/**
 * basePalette is the drop's six slots before softening. The address picks the mood (teal and iris
 * twice as likely as teal with iris or slate) and moves each shade at most one step; the card slot is
 * the surface the picture sits on, white or the dark card. The four shade choices are drawn once, in a
 * fixed order (deep, main, second or accent, tint), and each theme reads the same choice for the same
 * slot, so a drop's main colour is the same step in light and dark.
 */
export function basePalette(slug: string, dark: boolean): string[] {
  const r = rng(`${slug}:shade`)
  const choice = [r(), r(), r(), r()]
  const pick = (slot: number, a: string, b: string) => (choice[slot] < 0.5 ? a : b)
  const mood = ['teal', 'iris', 'duo', 'teal', 'iris', 'slate'][Math.floor(rng(`${slug}:mood`)() * 6)]
  if (!dark) {
    if (mood === 'teal') return [pick(0, T[800], T[900]), pick(1, T[500], T[600]), T[300], T[100], CARD_LIGHT, pick(2, I[300], I[500])]
    if (mood === 'iris') return [pick(0, I[800], I[900]), pick(1, I[500], I[600]), I[300], I[100], CARD_LIGHT, pick(2, T[300], T[500])]
    if (mood === 'duo') return [S[800], pick(1, T[500], T[600]), pick(2, I[300], I[500]), pick(3, T[100], I[100]), CARD_LIGHT, T[300]]
    return [S[800], pick(1, S[400], S[600]), T[500], S[200], CARD_LIGHT, I[500]]
  }
  if (mood === 'teal') return [T[100], pick(1, T[500], T[600]), T[300], '#164240', CARD_DARK, pick(2, I[300], I[500])]
  if (mood === 'iris') return [I[100], pick(1, I[500], I[600]), I[300], '#3A2C57', CARD_DARK, pick(2, T[300], T[500])]
  if (mood === 'duo') return [S[100], pick(1, T[500], T[600]), pick(2, I[300], I[500]), '#263347', CARD_DARK, T[300]]
  return [S[100], pick(1, S[400], S[600]), T[300], '#26334A', CARD_DARK, I[300]]
}

/** SOFT is how far each slot is mixed toward the card: the soft strength the design settled on. */
export const SOFT = [0.35, 0.4, 0.4, 0.25, 0, 0.45]
const soften = (c: string[]) => c.map((x, i) => mixHex(x, c[4], SOFT[i]))

type Rand = () => number

// shape attaches the hover drift, drawn after the shape's own numbers, as the prototype does.
function shape(r: Rand, s: Omit<PictureShape, 'drift'>, cx: number, cy: number): PictureShape {
  const ax = cx - W / 2
  const ay = cy - H / 2
  const d = Math.hypot(ax, ay) || 1
  const k = 3 + r() * 4
  const rot = (r() - 0.5) * 5
  return { ...s, drift: { dx: (ax / d) * k, dy: (ay / d) * k, rot } }
}

// bau draws one of five geometric shapes: circle, square, half circle, triangle, quarter circle.
function bau(r: Rand, k: number, x: number, y: number, z: number, paint: Paint): Omit<PictureShape, 'drift'> {
  const turn = Math.round(r() * 4) * 90
  if (k === 0) return { el: 'circle', attrs: { cx: x, cy: y, r: z / 2 }, paint }
  if (k === 1) return { el: 'rect', attrs: { x: x - z / 2, y: y - z / 2, width: z, height: z, transform: `rotate(${Math.round(r() * 30)} ${x} ${y})` }, paint }
  if (k === 2) return { el: 'path', attrs: { d: `M${x - z / 2} ${y} A${z / 2} ${z / 2} 0 0 1 ${x + z / 2} ${y} Z`, transform: `rotate(${turn} ${x} ${y})` }, paint }
  if (k === 3) return { el: 'polygon', attrs: { points: `${x},${y - z / 2} ${x + z / 2},${y + z / 2} ${x - z / 2},${y + z / 2}` }, paint }
  return { el: 'path', attrs: { d: `M${x} ${y} L${x + z} ${y} A${z} ${z} 0 0 1 ${x} ${y + z} Z`, transform: `rotate(${turn} ${x} ${y})` }, paint }
}

// blob draws a soft closed shape through n points around a centre, smoothed with quadratic curves.
function blob(r: Rand, cx: number, cy: number, rad: number, jitter = 0.42, n = 8, radii?: number[]): string {
  const rs = radii ?? Array.from({ length: n }, () => 0.72 + r() * jitter)
  const pts = rs.map((k, i) => {
    const a = (i / n) * Math.PI * 2
    return [cx + Math.cos(a) * rad * k, cy + Math.sin(a) * rad * k]
  })
  let d = `M${((pts[0][0] + pts[n - 1][0]) / 2).toFixed(1)} ${((pts[0][1] + pts[n - 1][1]) / 2).toFixed(1)}`
  for (let i = 0; i < n; i++) {
    const a = pts[i]
    const b = pts[(i + 1) % n]
    d += ` Q${a[0].toFixed(1)} ${a[1].toFixed(1)} ${((a[0] + b[0]) / 2).toFixed(1)} ${((a[1] + b[1]) / 2).toFixed(1)}`
  }
  return d + 'Z'
}

const VARIANTS: Record<Variant, (r: Rand) => PictureShape[]> = {
  // Four or five shapes, filled and outlined in turn, centred away from the edges (the largest may
  // still be cropped by the frame); the first is the tint.
  scatter(r) {
    const out: PictureShape[] = []
    const n = 4 + (r() < 0.5 ? 1 : 0)
    for (let i = 0; i < n; i++) {
      const x = 30 + r() * (W - 60)
      const y = 25 + r() * (H - 50)
      const z = 40 + r() * 70
      const k = Math.floor(r() * 5)
      const c = [1, 2, 0][i % 3]
      out.push(shape(r, bau(r, k, x, y, z, i % 2 ? { stroke: c } : { fill: i === 0 ? 3 : c }), x, y))
    }
    return out
  },
  // One large soft-filled shape and two outlines crossing it, cropped by the frame.
  overlap(r) {
    const out: PictureShape[] = []
    for (let i = 0; i < 3; i++) {
      const x = 60 + r() * 200
      const y = 40 + r() * 120
      const z = 120 + r() * 60
      const k = Math.floor(r() * 5)
      out.push(shape(r, bau(r, k, x, y, z, i === 0 ? { fill: 3 } : { stroke: [1, 0, 2][i] }), x, y))
    }
    return out
  },
  // Two soft-filled organic shapes and two outlines crossing them.
  loops(r) {
    const out: PictureShape[] = []
    for (let i = 0; i < 4; i++) {
      const cx = 50 + r() * 220
      const cy = 40 + r() * 120
      const d = blob(r, cx, cy, 50 + r() * 45)
      out.push(shape(r, i < 2 ? { el: 'path', attrs: { d }, paint: { fill: [3, 2][i] }, opacity: 0.75 } : { el: 'path', attrs: { d }, paint: { stroke: [1, 0][i - 2] } }, cx, cy))
    }
    return out
  },
  // One soft-filled shape, the same outline slipped beside it, and a small filled dot.
  single(r) {
    const cx = 130 + r() * 60
    const cy = 95 + r() * 10
    const radii = Array.from({ length: 8 }, () => 0.72 + r() * 0.42)
    const out: PictureShape[] = []
    out.push(shape(r, { el: 'path', attrs: { d: blob(r, cx, cy, 78, 0, 8, radii) }, paint: { fill: 3 } }, cx, cy))
    out.push(shape(r, { el: 'path', attrs: { d: blob(r, cx + 12, cy - 8, 78, 0, 8, radii) }, paint: { stroke: 1 } }, cx, cy))
    const sx = cx + 96 + r() * 20
    const sy = cy - 40 + r() * 70
    out.push(shape(r, { el: 'path', attrs: { d: blob(r, sx, sy, 14) }, paint: { fill: 2 } }, sx, sy))
    return out
  },
}

const ORDER: Variant[] = ['scatter', 'overlap', 'loops', 'single']

// cache keeps each drop's picture for the session: a card and its row, and every remount, reuse it.
// A picture is a few hundred bytes, and the bound only guards a session that sees an unusual number.
const cache = new Map<string, Picture>()

/** pictureOf draws a drop's picture from its address, the same every time, once per session. */
export function pictureOf(slug: string): Picture {
  const hit = cache.get(slug)
  if (hit) return hit
  if (cache.size >= 5000) cache.clear()
  const picture = draw(slug)
  cache.set(slug, picture)
  return picture
}

function draw(slug: string): Picture {
  const variant = ORDER[Math.floor(rng(`${slug}:variant`)() * 4)]
  return {
    variant,
    light: soften(basePalette(slug, false)),
    dark: soften(basePalette(slug, true)),
    shapes: VARIANTS[variant](rng(`${slug}:shapes`)),
  }
}
