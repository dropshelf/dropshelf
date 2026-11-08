import { expect, test } from 'vitest'
import { clampCrop, initialCrop, minDiameter, moveCrop, resizeCrop } from './crop'

test('a new image starts with the largest centred circle', () => {
  expect(initialCrop(800, 600)).toEqual({ x: 100, y: 0, d: 600 })
  expect(initialCrop(300, 500)).toEqual({ x: 0, y: 100, d: 300 })
})

test('moving stops at the edges instead of leaving the image', () => {
  const c = { x: 100, y: 100, d: 200 }
  expect(moveCrop(c, 50, -20, 800, 600)).toEqual({ x: 150, y: 80, d: 200 })
  expect(moveCrop(c, 9999, 9999, 800, 600)).toEqual({ x: 600, y: 400, d: 200 })
  expect(moveCrop(c, -9999, -9999, 800, 600)).toEqual({ x: 0, y: 0, d: 200 })
})

test('resizing keeps the centre, and stays between the smallest circle and the short side', () => {
  expect(resizeCrop({ x: 300, y: 200, d: 200 }, 100, 800, 600)).toEqual({ x: 350, y: 250, d: 100 })
  expect(resizeCrop({ x: 300, y: 200, d: 200 }, 9999, 800, 600)).toEqual({ x: 100, y: 0, d: 600 })
  expect(resizeCrop({ x: 300, y: 200, d: 200 }, 1, 800, 600).d).toBe(minDiameter(800, 600))
})

test('a circle grown near an edge moves inward rather than shrinking', () => {
  expect(resizeCrop({ x: 0, y: 0, d: 100 }, 300, 800, 600)).toEqual({ x: 0, y: 0, d: 300 })
})

test('the smallest circle is a tenth of the short side, at least 48px, never more than the image', () => {
  expect(minDiameter(2000, 1000)).toBe(100)
  expect(minDiameter(300, 200)).toBe(48)
  expect(minDiameter(40, 30)).toBe(30)
  expect(clampCrop({ x: 0, y: 0, d: 5 }, 40, 30)).toEqual({ x: 0, y: 0, d: 30 })
})
