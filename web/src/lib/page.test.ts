import { expect, test } from 'vitest'
import { pageMeta } from './page'

// The browser's twin of the server's PageMeta: the first title and meta description of a page, as a
// person reads them, cut to the field limits (design 2026-10-18 section 2).
test.each([
  ['plain', '<html><head><title>Lunch vote</title><meta name="description" content="Where we eat on Friday"></head><body></body></html>', 'Lunch vote', 'Where we eat on Friday'],
  ['capitals and attribute case', '<HEAD><TITLE>Lunch</TITLE><META NAME="Description" CONTENT="Food"></HEAD>', 'Lunch', 'Food'],
  ['whitespace collapsed', '<title>\n  Lunch\n\tvote  \n</title>', 'Lunch vote', ''],
  ['entities decoded', '<title>Fish &amp; chips</title>', 'Fish & chips', ''],
  ['a title of whitespace is none', '<title>   </title>', '', ''],
  ['no head at all', '<p>Hello</p>', '', ''],
  ['no title but a description', '<meta name="description" content="Only this">', '', 'Only this'],
  ['other metas are not descriptions', '<meta name="author" content="Kari"><meta property="og:description" content="no">', '', ''],
  ['the first of each wins', '<title>One</title><title>Two</title>', 'One', ''],
  ['cut to 120 characters', '<title>' + 'é'.repeat(130) + '</title>', 'é'.repeat(120), ''],
  ['a title past 64 KB is not seen', '<!--' + 'x'.repeat(70 * 1024) + '--><title>Late</title>', '', ''],
  ['a title in the body is not read', '<head></head><body><svg><title>Close</title></svg></body>', '', ''],
  ['control characters are dropped', '<title>a\u0007b &#1; c</title><meta name="description" content="x\u001fy">', 'ab c', 'xy'],
])('%s', (_name, html, title, description) => {
  expect(pageMeta(html)).toEqual({ title, description })
})

test('the description is cut to 1000 characters', () => {
  const { description } = pageMeta('<meta name="description" content="' + 'w '.repeat(700) + '">')
  expect(description.length).toBeLessThanOrEqual(1000)
  expect(description.length).toBeGreaterThan(0)
})
