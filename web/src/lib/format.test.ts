import { expect, test } from 'vitest'
import { formatBytes, formatCount } from './format'

test('formatBytes uses decimal units with one decimal above kB', () => {
  expect(formatBytes(0)).toBe('0 B')
  expect(formatBytes(12)).toBe('12 B')
  expect(formatBytes(830_000)).toBe('830.0 kB')
  expect(formatBytes(1_234_567)).toBe('1.2 MB')
  expect(formatBytes(104_857_600)).toBe('104.9 MB')
})

test('formatBytes stops at the largest unit it knows', () => {
  expect(formatBytes(2_000_000_000)).toBe('2.0 GB')
  expect(formatBytes(3_000_000_000_000)).toBe('3000.0 GB')
})

test('formatCount pluralises and groups thousands', () => {
  expect(formatCount(1, 'file')).toBe('1 file')
  expect(formatCount(2000, 'file')).toBe('2,000 files')
})

test('formatCount pluralises zero', () => {
  expect(formatCount(0, 'file')).toBe('0 files')
})
