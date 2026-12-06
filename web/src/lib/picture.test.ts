import { describe, expect, test } from 'vitest'
// The fixture internal/picture's Go test reads too; Vite parses it when this test runs.
import fixtures from './picture.fixtures.json'
import { basePalette, mixHex, pictureOf, SOFT } from './picture'

// The design system's ramps and the dark theme's tints and card surfaces: the only colours a
// picture may start from (design-system.md, Drop pictures).
const ALLOWED = new Set([
  '#CCFBF1', '#5EEAD4', '#14B8A6', '#0D9488', '#115E59', '#134E5A',
  '#ECE5FE', '#C8B0FE', '#A571FC', '#894BE1', '#5C2E9D', '#41206F',
  '#F1F5F9', '#E2E8F0', '#94A3B8', '#475569', '#1E293B',
  '#164240', '#3A2C57', '#263347', '#26334A', '#FFFFFF', '#162033',
])
const slugs = Array.from({ length: 60 }, (_, i) => `drop-${i}-${(i * 7919).toString(36)}`)

describe('pictureOf', () => {
  test('the same address always draws the same picture', () => {
    expect(pictureOf('field-notes')).toEqual(pictureOf('field-notes'))
    expect(pictureOf('field-notes')).not.toEqual(pictureOf('q3-roadmap'))
  })

  test('addresses spread over all four variations', () => {
    expect(new Set(slugs.map((s) => pictureOf(s).variant))).toEqual(new Set(['scatter', 'overlap', 'loops', 'single']))
  })

  test('each variation draws its number of shapes, mixing fills with thin lines', () => {
    for (const s of slugs) {
      const p = pictureOf(s)
      const n = p.shapes.length
      if (p.variant === 'scatter') expect(n === 4 || n === 5).toBe(true)
      if (p.variant === 'overlap') expect(n).toBe(3)
      if (p.variant === 'loops') expect(n).toBe(4)
      if (p.variant === 'single') expect(n).toBe(3)
      expect(p.shapes.some((sh) => 'fill' in sh.paint)).toBe(true)
      expect(p.shapes.some((sh) => 'stroke' in sh.paint)).toBe(true)
      for (const sh of p.shapes) {
        const i = 'fill' in sh.paint ? sh.paint.fill : sh.paint.stroke
        expect(i).toBeGreaterThanOrEqual(0)
        expect(i).toBeLessThanOrEqual(5)
      }
    }
  })

  test('on hover each shape drifts only a few pixels and turns a degree or two', () => {
    for (const s of slugs) for (const sh of pictureOf(s).shapes) {
      expect(Math.hypot(sh.drift.dx, sh.drift.dy)).toBeLessThanOrEqual(7.05)
      expect(Math.abs(sh.drift.rot)).toBeLessThanOrEqual(2.5)
    }
  })

  test('colours start from the design system only, in both themes', () => {
    for (const s of slugs) for (const dark of [false, true]) {
      for (const c of basePalette(s, dark)) expect(ALLOWED.has(c)).toBe(true)
      expect(basePalette(s, dark)[4]).toBe(dark ? '#162033' : '#FFFFFF')
    }
  })

  test('the soft strength mixes every colour toward the card surface by fixed amounts', () => {
    const base = basePalette('field-notes', false)
    const p = pictureOf('field-notes')
    expect(p.light).toEqual(base.map((c, i) => mixHex(c, base[4], SOFT[i])))
  })
})

describe('one drop, both themes', () => {
  test('the main colour is the same shade in light and dark, and so is the second colour of teal with iris', () => {
    for (const s of slugs) {
      const light = basePalette(s, false)
      const dark = basePalette(s, true)
      expect(dark[1]).toBe(light[1])
      if (light[0] === '#1E293B' && light[4] === '#FFFFFF' && light[2] !== '#14B8A6') expect(dark[2]).toBe(light[2])
    }
  })

  test('a drop’s picture is worked out once and then reused', () => {
    expect(pictureOf('field-notes')).toBe(pictureOf('field-notes'))
  })
})

describe('mixHex', () => {
  test('blends two colours channel by channel', () => {
    expect(mixHex('#000000', '#FFFFFF', 0)).toBe('#000000')
    expect(mixHex('#000000', '#FFFFFF', 1)).toBe('#FFFFFF')
    expect(mixHex('#000000', '#FFFFFF', 0.5)).toBe('#808080')
  })
})

// The drop host draws the same picture in Go (internal/picture). This file, written from the code
// above, is what both suites check, so the two never draw a drop differently. Rewrite it with
// WRITE_PICTURE_FIXTURES=1 after a change to the drawing.
const fixtureSlugs = [...slugs, 'a', '0', '9999', 'ask-me', 'design-review', 'a-b-c-d-e-f-g', 'x'.repeat(30) + '-' + 'y9'.repeat(16)]

function fixtureOf(slug: string) {
  const p = pictureOf(slug)
  return {
    slug,
    variant: p.variant,
    light: p.light,
    dark: p.dark,
    shapes: p.shapes.map((s) => ({
      el: s.el,
      attrs: Object.entries(s.attrs).map(([k, v]) => [k, String(v)]),
      paint: s.paint,
      opacity: s.opacity ?? null,
      drift: [s.drift.dx.toFixed(1), s.drift.dy.toFixed(1), s.drift.rot.toFixed(1)],
    })),
  }
}

describe('the shared fixture', () => {
  test('the shared fixture is what pictureOf draws', async () => {
    const want = fixtureSlugs.map(fixtureOf)
    // WRITE_PICTURE_FIXTURES=1 npx vitest run src/lib/picture.test.ts, from web/, writes the file
    // first. The dashboard is type-checked without Node's types, release image included, so process
    // and node:fs are reached here without them.
    const node = (globalThis as unknown as { process?: { env: Record<string, string | undefined>; cwd(): string } }).process
    if (node?.env.WRITE_PICTURE_FIXTURES === '1') {
      const fs: { writeFileSync(path: string, data: string): void } = await import(/* @vite-ignore */ ['node', 'fs'].join(':'))
      fs.writeFileSync(`${node.cwd()}/src/lib/picture.fixtures.json`, `[\n${want.map((w) => JSON.stringify(w)).join(',\n')}\n]\n`)
      return
    }
    expect(fixtures).toEqual(want)
  })
})
