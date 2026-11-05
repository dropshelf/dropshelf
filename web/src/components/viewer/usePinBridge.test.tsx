import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { usePinBridge, type PinSpec } from './usePinBridge'

const DROP = 'https://lunch.drop.example.com'

let frame: HTMLIFrameElement
let sent: unknown[]

beforeEach(() => {
  vi.useFakeTimers()
  frame = document.createElement('iframe')
  document.body.appendChild(frame)
  sent = []
  vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(((m: unknown, origin: string) => {
    expect(origin).toBe(DROP)
    sent.push(m)
  }) as Window['postMessage'])
})

afterEach(() => {
  frame.remove()
  vi.useRealTimers()
})

function bridge(enabled = true) {
  const ref = { current: frame }
  const r = renderHook(({ on }) => usePinBridge(ref, `${DROP}/`, on), { initialProps: { on: enabled } })
  act(() => r.result.current.onFrameLoad())
  return r
}

/** A message as the frame, or as anyone else, would send it. */
function from(data: unknown, { source = frame.contentWindow, origin = DROP }: { source?: MessageEventSource | null; origin?: string } = {}) {
  act(() => {
    window.dispatchEvent(new MessageEvent('message', { data, origin, source }))
  })
}

test('available becomes true on od:ready and false after 2 seconds of silence', () => {
  const r = bridge()
  expect(r.result.current.available).toBeNull()
  expect(sent).toContainEqual({ type: 'od:hello' })
  act(() => vi.advanceTimersByTime(750))
  expect(sent.filter((m) => (m as { type: string }).type === 'od:hello').length).toBeGreaterThanOrEqual(3)
  from({ type: 'od:ready', path: '/', width: 900, height: 2000 })
  expect(r.result.current.available).toBe(true)
  expect(r.result.current.path).toBe('/')

  const quiet = bridge()
  act(() => vi.advanceTimersByTime(2000))
  expect(quiet.result.current.available).toBe(false)
  const hellos = sent.length
  act(() => vi.advanceTimersByTime(1000))
  expect(sent.length).toBe(hellos)
})

test('a disabled bridge is unavailable and says nothing', () => {
  const r = bridge(false)
  expect(r.result.current.available).toBe(false)
  expect(sent).toEqual([])
})

test('od:picked, od:clicked, od:key, od:navigated and od:located reach the viewer', () => {
  const r = bridge()
  from({ type: 'od:ready', path: '/', width: 900, height: 2000 })
  const picked = vi.fn()
  const clicked = vi.fn()
  const key = vi.fn()
  act(() => {
    r.result.current.onPicked(picked)
    r.result.current.onClicked(clicked)
    r.result.current.onKey(key)
  })
  const anchor = { path: '/', selector: '#march', tag: 'p', text: 'March', box: { x: 0, y: 1, w: 1, h: 1 }, width: 900 }
  from({ type: 'od:picked', anchor, at: { left: 10, top: 20 } })
  expect(picked).toHaveBeenCalledWith({ anchor, at: { left: 10, top: 20 } })
  from({ type: 'od:clicked', id: 'C1' })
  expect(clicked).toHaveBeenCalledWith('C1')
  from({ type: 'od:key', key: 'm' })
  from({ type: 'od:key', key: 'Escape' })
  from({ type: 'od:key', key: 'x' })
  expect(key.mock.calls).toEqual([['m'], ['Escape']])
  from({ type: 'od:navigated', path: '/about' })
  expect(r.result.current.path).toBe('/about')
  from({ type: 'od:located', results: [{ id: 'C1', found: false, visible: false }] })
  expect(r.result.current.located.get('C1')).toEqual({ found: false, visible: false })
})

test('a message from another window or another origin is ignored', () => {
  const r = bridge()
  const other = document.createElement('iframe')
  document.body.appendChild(other)
  from({ type: 'od:ready', path: '/', width: 1, height: 1 }, { source: other.contentWindow })
  from({ type: 'od:ready', path: '/', width: 1, height: 1 }, { source: window })
  from({ type: 'od:ready', path: '/', width: 1, height: 1 }, { origin: 'https://evil.example.com' })
  expect(r.result.current.available).toBeNull()
  const picked = vi.fn()
  act(() => r.result.current.onPicked(picked))
  from({ type: 'od:picked', anchor: {}, at: { left: 0, top: 0 } }, { origin: 'https://drop.example.com' })
  expect(picked).not.toHaveBeenCalled()
  other.remove()
})

test('setPins sends only ids, numbers, resolved flags, selectors and points', () => {
  const r = bridge()
  from({ type: 'od:ready', path: '/', width: 900, height: 2000 })
  sent = []
  const withText = { id: 'C1', number: 3, resolved: false, selector: '#march', tag: 'p', text: 'March', point: { x: 0.25, y: 0.5 }, body: 'Make March blue', author: 'Kari' } as PinSpec
  act(() => r.result.current.setPins([withText]))
  // The point is where in the element the click landed: the frame draws the pin's tip there.
  expect(sent).toEqual([{ type: 'od:pins', pins: [{ id: 'C1', number: 3, resolved: false, selector: '#march', tag: 'p', text: 'March', point: { x: 0.25, y: 0.5 } }] }])
  act(() => {
    r.result.current.setMode(true)
    r.result.current.focus('C1')
  })
  expect(sent.slice(1)).toEqual([{ type: 'od:mode', on: true }, { type: 'od:focus', id: 'C1' }])
})

test('a reload re-runs the handshake and sends the mode and pins again', () => {
  const r = bridge()
  from({ type: 'od:ready', path: '/', width: 900, height: 2000 })
  act(() => {
    r.result.current.setMode(true)
    r.result.current.setPins([{ id: 'C1', number: 1, resolved: false, selector: '#a', tag: 'p', text: '' }])
  })
  sent = []
  act(() => r.result.current.onFrameLoad())
  expect(r.result.current.available).toBeNull()
  expect(sent).toEqual([{ type: 'od:hello' }])
  from({ type: 'od:ready', path: '/', width: 900, height: 2000 })
  expect(r.result.current.available).toBe(true)
  expect(sent.slice(1)).toEqual([
    { type: 'od:mode', on: true },
    { type: 'od:pins', pins: [{ id: 'C1', number: 1, resolved: false, selector: '#a', tag: 'p', text: '' }] },
  ])
})

// The drop's own JavaScript runs with the frame's window and origin, so it passes both checks: what it
// sends has to be checked as data (design 2026-10-24 section 6.4).
test('a malformed od:picked or od:located is dropped', () => {
  const r = bridge()
  from({ type: 'od:ready', path: '/', width: 900, height: 2000 })
  const picked = vi.fn()
  act(() => r.result.current.onPicked(picked))
  for (const bad of [{}, { anchor: null, at: { left: 1, top: 2 } }, { anchor: {}, at: null }, { anchor: {}, at: { left: 'x', top: 2 } }, { anchor: {}, at: { left: Infinity, top: 2 } }]) {
    from({ type: 'od:picked', ...bad })
  }
  expect(picked).not.toHaveBeenCalled()
  from({ type: 'od:located', results: [null, 7, { id: 'C1', found: true, visible: true }] })
  expect([...r.result.current.located.keys()]).toEqual(['C1'])
})

test('available goes back to unknown when the drop changes, until the new frame answers', () => {
  const ref = { current: frame }
  const r = renderHook(({ url }) => usePinBridge(ref, url, true), { initialProps: { url: `${DROP}/` } })
  act(() => r.result.current.onFrameLoad())
  from({ type: 'od:ready', path: '/', width: 900, height: 2000 })
  expect(r.result.current.available).toBe(true)
  r.rerender({ url: 'https://dinner.drop.example.com/' })
  expect(r.result.current.available).toBeNull()
})
