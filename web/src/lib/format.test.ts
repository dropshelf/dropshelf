import { expect, test } from 'vitest'
import { charsOver, formatBinary, formatBytes, formatConfigBytes, formatCount, formatLimit } from './format'

test('formatBytes uses decimal units with one decimal above kB and no trailing .0', () => {
  expect(formatBytes(0)).toBe('0 B')
  expect(formatBytes(12)).toBe('12 B')
  expect(formatBytes(830_000)).toBe('830 kB')
  expect(formatBytes(2048)).toBe('2 kB')
  expect(formatBytes(1_234_567)).toBe('1.2 MB')
  expect(formatBytes(3_900_000)).toBe('3.9 MB')
  expect(formatBytes(99_000_000)).toBe('99 MB')
  expect(formatBytes(104_857_600)).toBe('104.9 MB')
  expect(formatBytes(1_000_000_000)).toBe('1 GB')
  expect(formatBytes(1_600_000_000)).toBe('1.6 GB')
})

test('formatBytes stops at the largest unit it knows', () => {
  expect(formatBytes(2_000_000_000)).toBe('2 GB')
  expect(formatBytes(3_000_000_000_000)).toBe('3000 GB')
})

// A limit is configured in binary units and the design writes it as "1 GB", never "1.1 GB" or "GiB".
test('formatLimit writes whole binary units plainly and everything else like formatBytes', () => {
  expect(formatLimit(2 ** 30)).toBe('1 GB')
  expect(formatLimit(500 * 2 ** 20)).toBe('500 MB')
  expect(formatLimit(25 * 2 ** 20)).toBe('25 MB')
  expect(formatLimit(1_234_567)).toBe('1.2 MB')
  expect(formatLimit(1.5 * 2 ** 30)).toBe('1.5 GB')
  expect(formatBinary(99e6)).toBe('94.4 MB')
  expect(formatBinary(2 ** 30)).toBe('1 GB')
  expect(formatBinary(1.1e9)).toBe('1 GB')
  expect(formatBinary(1.06e9)).toBe('1010.9 MB')
})

test('formatCount pluralises and groups thousands', () => {
  expect(formatCount(1, 'file')).toBe('1 file')
  expect(formatCount(2000, 'file')).toBe('2,000 files')
})

test('formatCount pluralises zero', () => {
  expect(formatCount(0, 'file')).toBe('0 files')
})

// The configuration's own spelling, which internal/config's Bytes.String writes: whole binary units
// when exact, otherwise the count. This is what an operator typed, so it is what a quota field says.
test('formatConfigBytes writes sizes the way the configuration reads them', () => {
  expect(formatConfigBytes(5 * 2 ** 30)).toBe('5GB')
  expect(formatConfigBytes(100 * 2 ** 20)).toBe('100MB')
  expect(formatConfigBytes(2048)).toBe('2KB')
  expect(formatConfigBytes(1_500_000)).toBe('1500000')
  expect(formatConfigBytes(0)).toBe('0')
})

test('charsOver counts the characters to take off the end to fit the byte cap', () => {
  expect(charsOver('abc', 3)).toBe(0)
  expect(charsOver('abcd', 3)).toBe(1)
  // å is two bytes: 1026 bytes against 1024 is one character over.
  expect(charsOver('å'.repeat(513), 1024)).toBe(1)
  // Three bytes over: the last two-byte å covers two, then one more character.
  expect(charsOver('xå' + 'å', 2)).toBe(2)
  // A four-byte emoji is one character.
  expect(charsOver('ok😀', 2)).toBe(1)
})
