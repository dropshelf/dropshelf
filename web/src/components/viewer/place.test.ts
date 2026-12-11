import { expect, test } from 'vitest'
import { holdAtEdge, jumped, place } from './place'

const stage = { left: 0, top: 0, width: 1000, height: 700 }
const frame = { left: 16, top: 16, width: 968, height: 668 }
const size = { width: 360, height: 200 }
const pin = (left: number, top: number) => ({ left, top, width: 26, height: 26 })

test("beside the pin by default, its top level with the pin's", () => {
  expect(place(pin(100, 100), frame, stage, size)).toEqual({ left: 16 + 100 + 26 + 8, top: 16 + 100, side: 'below-right' })
})

test('the gap can be given', () => {
  expect(place(pin(100, 100), frame, stage, size, 20)).toEqual({ left: 16 + 100 + 26 + 20, top: 16 + 100, side: 'below-right' })
})

test('flips left near the right edge', () => {
  expect(place(pin(900, 100), frame, stage, size)).toEqual({ left: 16 + 900 - 8 - 360, top: 116, side: 'below-left' })
})

test("flips up near the bottom, its bottom level with the pin's", () => {
  expect(place(pin(100, 600), frame, stage, size)).toEqual({ left: 150, top: 16 + 600 + 26 - 200, side: 'above-right' })
})

test('both in the corner', () => {
  expect(place(pin(900, 600), frame, stage, size)).toEqual({ left: 16 + 900 - 8 - 360, top: 16 + 600 + 26 - 200, side: 'above-left' })
})

// Beside the pin on neither side, it would lie over the pin: it goes under it, or over it, instead.
test('too wide for either side, it goes below the pin and clear of it', () => {
  const narrow = { left: 0, top: 0, width: 300, height: 700 }
  const at = place(pin(100, 100), { left: 16, top: 16, width: 268, height: 668 }, narrow, { width: 280, height: 200 })
  expect(at.top).toBe(16 + 100 + 26 + 8)
  expect(at.side).toBe('below-right')
  const low = place(pin(100, 600), { left: 16, top: 16, width: 268, height: 668 }, narrow, { width: 280, height: 200 })
  expect(low.top).toBe(16 + 600 - 8 - 200)
  expect(low.side).toBe('above-right')
})

test('held inside the stage when it fits on no side', () => {
  const narrow = { left: 0, top: 0, width: 300, height: 700 }
  const at = place(pin(100, 100), { left: 16, top: 16, width: 268, height: 668 }, narrow, { width: 280, height: 200 })
  expect(at.left).toBeGreaterThanOrEqual(0)
  expect(at.left + 280).toBeLessThanOrEqual(300)
  // A box wider or taller than the stage starts at its edge, so its top and its left are in reach.
  const big = place(pin(100, 100), { left: 16, top: 16, width: 268, height: 668 }, narrow, { width: 360, height: 900 })
  expect(big.left).toBe(0)
  expect(big.top).toBe(0)
})

test('beside a narrow frame it may lie over the stage', () => {
  const phone = { left: 305, top: 16, width: 390, height: 668 }
  const at = place(pin(280, 100), phone, stage, size)
  expect(at.side).toBe('below-right')
  expect(at.left + 360).toBeGreaterThan(phone.left + phone.width)
  expect(at.left + 360).toBeLessThanOrEqual(1000)
})

test('holdAtEdge pulls a pin back to the nearest point of the frame', () => {
  expect(holdAtEdge(pin(100, -300), frame)).toEqual(pin(100, 0))
  expect(holdAtEdge(pin(100, 900), frame)).toEqual(pin(100, 668 - 26))
  expect(holdAtEdge(pin(-80, 100), frame)).toEqual(pin(0, 100))
  expect(holdAtEdge(pin(2000, 100), frame)).toEqual(pin(968 - 26, 100))
  expect(holdAtEdge(pin(100, 100), frame)).toEqual(pin(100, 100))
})

test('jumped is false for 24 and true for 25', () => {
  expect(jumped(null, { left: 500, top: 500 })).toBe(false)
  expect(jumped({ left: 0, top: 0 }, { left: 24, top: 0 })).toBe(false)
  expect(jumped({ left: 0, top: 0 }, { left: 25, top: 0 })).toBe(true)
  expect(jumped({ left: 0, top: 0 }, { left: 0, top: -25 })).toBe(true)
})

test('where it fits neither above nor below, it takes the side with more room and says so', () => {
  // A tall card: 384 of room from the pin's top down, 342 from its bottom up. Down, held to the stage's bottom.
  const tall = { width: 360, height: 420 }
  expect(place(pin(100, 300), frame, stage, tall)).toEqual({ left: 150, top: 700 - 420, side: 'below-right' })
  // Lower down there is more room above.
  expect(place(pin(100, 400), frame, stage, tall)).toEqual({ left: 150, top: 16 + 400 + 26 - 420, side: 'above-right' })
  // The same across: a wide box beside a pin in the middle goes where there is more room.
  const wide = { width: 600, height: 200 }
  expect(place(pin(400, 100), frame, stage, wide).side).toBe('below-right')
  expect(place(pin(600, 100), frame, stage, wide).side).toBe('below-left')
})
