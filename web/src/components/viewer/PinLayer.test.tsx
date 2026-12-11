import { act, fireEvent, render, screen } from '@testing-library/react'
import { useRef } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import PinLayer from './PinLayer'
import type { Tracked } from './usePinBridge'

// The layer fills a stage of 1000 by 700; the frame sits 16px in; the child is 360 by 200.
let frameBox = { left: 16, top: 16, width: 968, height: 668 }
const rect = (b: { left: number; top: number; width: number; height: number }) => ({ ...b, x: b.left, y: b.top, right: b.left + b.width, bottom: b.top + b.height, toJSON: () => b }) as DOMRect

beforeEach(() => {
  frameBox = { left: 16, top: 16, width: 968, height: 668 }
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    if (this.tagName === 'IFRAME') return rect(frameBox)
    if (this.dataset.pinLayer !== undefined) return rect({ left: 0, top: 0, width: 1000, height: 700 })
    if (this.dataset.side !== undefined) return rect({ left: 0, top: 0, width: 360, height: 200 })
    return rect({ left: 0, top: 0, width: 0, height: 0 })
  })
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.useRealTimers()
})

function Harness({ tracked, hold = false, noFrame = false }: { tracked: Tracked | null; hold?: boolean; noFrame?: boolean }) {
  const frame = useRef<HTMLIFrameElement>(null)
  return (
    <div data-testid="scroller">
      {!noFrame && <iframe ref={frame} title="page" />}
      <PinLayer frame={frame} tracked={tracked} holdOutOfView={hold}>
        {(at) => (
          <p data-testid="child" data-settling={String(at.settling)}>
            {at.side}
          </p>
        )}
      </PinLayer>
    </div>
  )
}
const at = (left: number, top: number, inView = true): Tracked => ({ id: 'C1', rect: { left, top, width: 26, height: 26 }, inView })
const where = () => {
  const box = screen.getByTestId('child').parentElement!
  return { left: box.style.left, top: box.style.top, side: box.dataset.side }
}

test('renders nothing without a rectangle', () => {
  const r = render(<Harness tracked={null} />)
  expect(r.container.querySelector('[data-pin-layer]')).toBeNull()
  r.rerender(<Harness tracked={{ id: 'C1', rect: null, inView: false }} />)
  expect(screen.queryByTestId('child')).toBeNull()
  expect(r.container.querySelector('[data-pin-layer]')).toBeNull()
})

test('places its child below and to the right of the pin, in the layer', () => {
  render(<Harness tracked={at(100, 100)} />)
  expect(where()).toEqual({ left: '150px', top: '116px', side: 'below-right' })
  expect(screen.getByTestId('child')).toHaveTextContent('below-right')
  // The child takes presses; the layer around it lets them through to the page.
  expect(screen.getByTestId('child').parentElement).toHaveClass('pointer-events-auto')
})

test('renders nothing when the pin is out of view, unless told to hold', () => {
  const r = render(<Harness tracked={at(100, -300, false)} />)
  expect(screen.queryByTestId('child')).toBeNull()
  r.rerender(<Harness tracked={at(100, -300, false)} hold />)
  // Held at the frame's top edge: the pin counts as at top 0.
  expect(where()).toEqual({ left: '150px', top: `${16 + 0}px`, side: 'below-right' })
})

test('follows a new rectangle', () => {
  const r = render(<Harness tracked={at(100, 100)} />)
  r.rerender(<Harness tracked={at(900, 600)} />)
  // Rising from a pin this low it would end in the toolbar's band, so it is held above the band.
  expect(where()).toEqual({ left: `${16 + 900 - 8 - 360}px`, top: `${700 - 80 - 200}px`, side: 'above-left' })
})

test("adds the scroll of the frame's container", () => {
  render(<Harness tracked={at(100, 300)} />)
  expect(where().top).toBe(`${16 + 300}px`)
  // The stage scrolled by 120: the frame is that much higher in the layer.
  frameBox = { ...frameBox, top: 16 - 120 }
  fireEvent.scroll(screen.getByTestId('scroller'))
  expect(where().top).toBe(`${16 - 120 + 300}px`)
})

test('says how tall the stage is, for what it holds to size itself by', () => {
  const r = render(<Harness tracked={at(100, 100)} />)
  expect((r.container.querySelector('[data-pin-layer]') as HTMLElement).style.getPropertyValue('--stage-h')).toBe('700px')
})

test('settling is true for 300 ms after it appears and after a jump', () => {
  vi.useFakeTimers()
  const r = render(<Harness tracked={at(100, 100)} />)
  const settling = () => screen.getByTestId('child').dataset.settling
  // Appearing is a move from nowhere: a press that was on its way to the page does not send.
  expect(settling()).toBe('true')
  act(() => void vi.advanceTimersByTime(299))
  expect(settling()).toBe('true')
  act(() => void vi.advanceTimersByTime(1))
  expect(settling()).toBe('false')
  // A small move is not a jump.
  r.rerender(<Harness tracked={at(110, 100)} />)
  expect(settling()).toBe('false')
  r.rerender(<Harness tracked={at(400, 100)} />)
  expect(settling()).toBe('true')
  act(() => void vi.advanceTimersByTime(299))
  expect(settling()).toBe('true')
  act(() => void vi.advanceTimersByTime(1))
  expect(settling()).toBe('false')
  // A second jump while settling starts the wait again.
  r.rerender(<Harness tracked={at(100, 100)} />)
  act(() => void vi.advanceTimersByTime(200))
  r.rerender(<Harness tracked={at(400, 100)} />)
  act(() => void vi.advanceTimersByTime(200))
  expect(settling()).toBe('true')
  act(() => void vi.advanceTimersByTime(100))
  expect(settling()).toBe('false')
})

// The page says where the pin is, and could walk it across the stage in steps too small to count
// one by one. The distance is from where the child last rested, so the steps add up.
test('many small moves add up to a jump', () => {
  vi.useFakeTimers()
  const r = render(<Harness tracked={at(100, 100)} />)
  const settling = () => screen.getByTestId('child').dataset.settling
  act(() => void vi.advanceTimersByTime(300))
  expect(settling()).toBe('false')
  r.rerender(<Harness tracked={at(120, 100)} />)
  expect(settling()).toBe('false')
  r.rerender(<Harness tracked={at(140, 100)} />)
  expect(settling()).toBe('true')
  // While it keeps moving it keeps settling, however small each step.
  for (let x = 160; x <= 400; x += 20) {
    act(() => void vi.advanceTimersByTime(16))
    r.rerender(<Harness tracked={at(x, 100)} />)
    expect(settling()).toBe('true')
  }
  act(() => void vi.advanceTimersByTime(300))
  expect(settling()).toBe('false')
  // Rested where it stopped: a small move from there is small again.
  r.rerender(<Harness tracked={at(410, 100)} />)
  expect(settling()).toBe('false')
})

test('until it is placed the child is unseen but can take the focus, and takes no press', () => {
  // With nothing to measure against, it stays as it is before its first placement.
  render(<Harness tracked={at(100, 100)} noFrame />)
  const box = screen.getByTestId('child').parentElement!
  // A hidden element cannot be focused, and what the layer holds focuses itself as it mounts.
  expect(box.style.visibility).not.toBe('hidden')
  expect(box.style.opacity).toBe('0')
  expect(box.style.pointerEvents).toBe('none')
})

test('the child keeps its own width wherever it is placed', () => {
  render(<Harness tracked={at(900, 100)} />)
  expect(screen.getByTestId('child').parentElement).toHaveClass('w-max')
})

test('coming back after its pin was gone is settling again', () => {
  vi.useFakeTimers()
  const r = render(<Harness tracked={at(100, 100)} />)
  act(() => void vi.advanceTimersByTime(300))
  r.rerender(<Harness tracked={{ id: 'C1', rect: null, inView: false }} />)
  r.rerender(<Harness tracked={at(105, 100)} />)
  expect(screen.getByTestId('child').dataset.settling).toBe('true')
  act(() => void vi.advanceTimersByTime(300))
  expect(screen.getByTestId('child').dataset.settling).toBe('false')
})

// The toolbar floats over the bottom of the stage, above the layer. What the layer holds ends above
// it, so its Send is never under the toolbar.
test('the child ends above the band the toolbar floats in', () => {
  render(<Harness tracked={at(400, 470)} />)
  const top = parseFloat(where().top!)
  expect(top + 200).toBeLessThanOrEqual(700 - 80)
})
