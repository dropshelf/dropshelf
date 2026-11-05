import { expect, test } from 'vitest'
import { spotLabel } from './useCommentMode'

const anchor = (text: string) => ({ path: '/', selector: '#x', tag: 'p', text, box: { x: 0, y: 0, w: 1, h: 1 }, width: 900 })

test('a spot is named by its text in quotes, cut at 40 characters, or by its tag when it has none', () => {
  expect(spotLabel(anchor('March'))).toBe('"March"')
  expect(spotLabel(anchor('  '))).toBe('p')
  expect(spotLabel(anchor('a'.repeat(41)))).toBe(`"${'a'.repeat(39)}…"`)
})

test('the cut counts characters, so an emoji at the edge is never split in half', () => {
  const label = spotLabel(anchor('a'.repeat(38) + '😀😀b'))
  expect(label).toBe(`"${'a'.repeat(38)}😀…"`)
  // No lone half of a surrogate pair is left behind.
  expect(label).not.toMatch(/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/)
})
