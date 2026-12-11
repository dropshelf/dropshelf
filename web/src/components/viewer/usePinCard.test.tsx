import { act, renderHook } from '@testing-library/react'
import type { FocusEvent } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { CROSS_WITHIN, OPEN_AFTER, usePinCard } from './usePinCard'

beforeEach(() => {
  vi.useFakeTimers()
})
afterEach(() => {
  vi.useRealTimers()
})

type Props = { enabled: boolean; hovered: string | null; text: string[]; gone: string[] }
/** The hook with a frame that plays hovers, clicks and presses. */
function card(start: Partial<Props> = {}) {
  const frame = { clicked: null as ((id: string, key: boolean) => void) | null, press: null as (() => void) | null }
  const refocus = vi.fn()
  const onClicked = (fn: ((id: string, key: boolean) => void) | null) => void (frame.clicked = fn)
  const onPress = (fn: (() => void) | null) => void (frame.press = fn)
  const r = renderHook(
    (p: Props) => usePinCard({ enabled: p.enabled, hovered: p.hovered, hasText: (id) => p.text.includes(id), onPage: (id) => !p.gone.includes(id), onClicked, onPress, refocus }),
    { initialProps: { enabled: true, hovered: null, text: [], gone: [], ...start } },
  )
  let props: Props = { enabled: true, hovered: null, text: [], gone: [], ...start }
  const set = (next: Partial<Props>) => {
    props = { ...props, ...next }
    r.rerender(props)
  }
  return {
    get id() {
      return r.result.current.id
    },
    get api() {
      return r.result.current
    },
    set,
    hover: (id: string | null) => set({ hovered: id }),
    wait: (ms: number) => act(() => void vi.advanceTimersByTime(ms)),
    click: (id: string, key = false) => act(() => frame.clicked?.(id, key)),
    press: () => act(() => frame.press?.()),
    refocus,
  }
}
const blurTo = (to: Node | null, from: HTMLElement) => ({ relatedTarget: to, currentTarget: from }) as unknown as FocusEvent

test('the waits are 80 ms to open and 250 ms to cross', () => {
  expect(OPEN_AFTER).toBe(80)
  expect(CROSS_WITHIN).toBe(250)
})

test('opens after 80 ms on a pin and not before', () => {
  const c = card()
  c.hover('C1')
  c.wait(79)
  expect(c.id).toBeNull()
  c.wait(1)
  expect(c.id).toBe('C1')
  expect(c.api.held).toBe(false)
  expect(c.api.focusReply).toBe(0)
})

test('a pointer that leaves within 80 ms opens nothing', () => {
  const c = card()
  c.hover('C1')
  c.wait(60)
  c.hover(null)
  c.wait(500)
  expect(c.id).toBeNull()
})

test('survives the pointer leaving the pin for under 250 ms when it enters the card', () => {
  const c = card()
  c.hover('C1')
  c.wait(150)
  c.hover(null)
  c.wait(249)
  act(() => c.api.cardProps.onPointerEnter())
  c.wait(1000)
  expect(c.id).toBe('C1')
})

test('closes 250 ms after the pointer leaves both', () => {
  const c = card()
  c.hover('C1')
  c.wait(150)
  c.hover(null)
  c.wait(249)
  expect(c.id).toBe('C1')
  c.wait(1)
  expect(c.id).toBeNull()
  // And after leaving the card, when the pin is no longer hovered.
  c.hover('C1')
  c.wait(150)
  c.hover(null)
  act(() => c.api.cardProps.onPointerEnter())
  c.wait(1000)
  act(() => c.api.cardProps.onPointerLeave())
  c.wait(249)
  expect(c.id).toBe('C1')
  c.wait(1)
  expect(c.id).toBeNull()
})

test('moving from one pin to another moves the card there', () => {
  const c = card()
  c.hover('C1')
  c.wait(150)
  c.hover('C2')
  c.wait(150)
  expect(c.id).toBe('C2')
  c.wait(1000)
  expect(c.id).toBe('C2')
})

test('a click holds it open past the pointer leaving', () => {
  const c = card()
  c.hover('C1')
  c.wait(150)
  c.click('C1')
  expect(c.api.held).toBe(true)
  c.hover(null)
  c.wait(5000)
  expect(c.id).toBe('C1')
  // Hovering another pin does not take a held card away.
  c.hover('C2')
  c.wait(1000)
  expect(c.id).toBe('C1')
})

test('a tap, a click with no hover before it, opens the card held', () => {
  const c = card()
  c.click('C1')
  expect(c.id).toBe('C1')
  expect(c.api.held).toBe(true)
})

test('a click on another pin moves it there', () => {
  const c = card()
  c.click('C1')
  c.click('C2')
  expect(c.id).toBe('C2')
  expect(c.api.held).toBe(true)
})

test('a press on the page closes a held card with no text and keeps one with text', () => {
  const c = card()
  c.click('C1')
  c.press()
  expect(c.id).toBeNull()
  c.click('C1')
  c.set({ text: ['C1'] })
  c.press()
  expect(c.id).toBe('C1')
})

test('a press elsewhere on the dashboard closes a held card, and one inside the card does not', () => {
  const c = card()
  c.click('C1')
  const inside = document.body.appendChild(document.createElement('div'))
  inside.dataset.pinCard = ''
  act(() => void inside.dispatchEvent(new Event('pointerdown', { bubbles: true })))
  expect(c.id).toBe('C1')
  act(() => void document.body.dispatchEvent(new Event('pointerdown', { bubbles: true })))
  expect(c.id).toBeNull()
  inside.remove()
})

/** A card on the page with a field in it, as the hook finds the focus: by where it really is. */
function onPage() {
  const root = document.createElement('div')
  root.setAttribute('data-pin-card', '')
  const field = root.appendChild(document.createElement('textarea'))
  const outside = document.body.appendChild(document.createElement('button'))
  document.body.appendChild(root)
  return { root, field, outside, remove: () => (root.remove(), outside.remove()) }
}

test('text in the reply draft keeps open a card the reader has been in', () => {
  const c = card({ text: ['C1'] })
  const el = onPage()
  c.hover('C1')
  c.wait(150)
  // The reader comes into the card and leaves it again.
  el.field.focus()
  act(() => c.api.cardProps.onFocus())
  el.outside.focus()
  act(() => c.api.cardProps.onBlur(blurTo(el.outside, el.root)))
  c.hover(null)
  c.wait(5000)
  expect(c.id).toBe('C1')
  // Another pin hovered does not take it away either.
  c.hover('C2')
  c.wait(1000)
  expect(c.id).toBe('C1')
  // Once the text is gone and nothing else holds it, it closes.
  c.hover(null)
  c.set({ text: [] })
  c.wait(250)
  expect(c.id).toBeNull()
  el.remove()
})

test('a card the pointer opened in passing closes though a reply was left for its comment earlier', () => {
  const c = card({ text: ['C1'] })
  c.hover('C1')
  c.wait(150)
  expect(c.id).toBe('C1')
  c.hover(null)
  c.wait(250)
  expect(c.id).toBeNull()
  // And it does not stand in the way of another pin's card.
  c.hover('C1')
  c.wait(150)
  c.hover('C2')
  c.wait(150)
  expect(c.id).toBe('C2')
})

test('a press on the page closes a card that only passing opened, whatever reply was left', () => {
  const c = card({ text: ['C1'] })
  c.hover('C1')
  c.wait(150)
  c.press()
  expect(c.id).toBeNull()
})

test('focus inside keeps it open', () => {
  const c = card()
  const el = onPage()
  c.hover('C1')
  c.wait(150)
  el.field.focus()
  act(() => c.api.cardProps.onFocus())
  c.hover(null)
  c.wait(5000)
  expect(c.id).toBe('C1')
  // Focus moving within the card changes nothing; leaving it lets the card close.
  act(() => c.api.cardProps.onBlur(blurTo(el.root.appendChild(document.createElement('button')), el.root)))
  c.wait(5000)
  expect(c.id).toBe('C1')
  el.outside.focus()
  act(() => c.api.cardProps.onBlur(blurTo(null, el.root)))
  c.wait(250)
  expect(c.id).toBeNull()
  el.remove()
})

// A reply sent takes its box, and the focus in it, off the page. No blur is heard for an element
// that is removed, so the focus is looked for where it is and not remembered.
test('focus that went with its element does not hold the card', () => {
  const c = card()
  const el = onPage()
  c.hover('C1')
  c.wait(150)
  el.field.focus()
  act(() => c.api.cardProps.onFocus())
  el.field.remove()
  c.hover(null)
  c.wait(250)
  expect(c.id).toBeNull()
  // Nor does it stop another pin's card from opening.
  c.hover('C2')
  c.wait(150)
  expect(c.id).toBe('C2')
  el.remove()
})

test('a keyboard click sets focusReply, a mouse click does not', () => {
  const c = card()
  c.click('C1', false)
  expect(c.api.focusReply).toBe(0)
  c.click('C1', true)
  const first = c.api.focusReply
  expect(first).toBeGreaterThan(0)
  expect(c.api.held).toBe(true)
  // Pressed again from the keyboard, it asks again: the focus may have gone back to the page since.
  c.click('C1', true)
  expect(c.api.focusReply).toBeGreaterThan(first)
})

test('close with refocus calls refocus with the id', () => {
  const c = card()
  c.click('C1', true)
  act(() => c.api.close({ refocus: true }))
  expect(c.id).toBeNull()
  expect(c.refocus).toHaveBeenCalledWith('C1')
  c.click('C1')
  act(() => c.api.close())
  expect(c.refocus).toHaveBeenCalledTimes(1)
})

test('after Esc hands the focus back, the marker having it does not open the card again', () => {
  const c = card({ hovered: 'C1' })
  c.click('C1', true)
  act(() => c.api.close({ refocus: true }))
  // The marker takes the focus, which the frame reports as a hover.
  c.hover(null)
  c.hover('C1')
  c.wait(1000)
  expect(c.id).toBeNull()
  // Leaving it and coming back is a new hover.
  c.hover(null)
  c.wait(300)
  c.hover('C1')
  c.wait(150)
  expect(c.id).toBe('C1')
})

test('disabled, nothing opens and an open card closes', () => {
  const c = card({ enabled: false })
  c.hover('C1')
  c.wait(1000)
  expect(c.id).toBeNull()
  c.click('C1')
  expect(c.id).toBeNull()
  c.set({ enabled: true, hovered: null })
  c.click('C1')
  expect(c.id).toBe('C1')
  c.set({ enabled: false })
  expect(c.id).toBeNull()
})

test('the comment leaving the page closes it', () => {
  const c = card()
  c.click('C1')
  c.set({ gone: ['C1'] })
  expect(c.id).toBeNull()
  // With a reply being typed too: the card goes, and the hook has no hand on the draft.
  c.set({ gone: [], text: ['C2'] })
  c.click('C2')
  c.set({ gone: ['C2'] })
  expect(c.id).toBeNull()
  // A pin that is not on the page opens nothing.
  c.hover('C2')
  c.wait(150)
  expect(c.id).toBeNull()
})

// A real click on a pin gives the frame the focus first. One that arrives while the focus is in a
// card is not the reader's, and does not take the card they are writing in away.
test('a click reported while the focus is in another card does not replace that card', () => {
  const c = card()
  const el = onPage()
  c.click('C1')
  el.field.focus()
  act(() => c.api.cardProps.onFocus())
  c.click('C2', true)
  expect(c.id).toBe('C1')
  // The same pin clicked again is no replacement, and the focus gone elsewhere frees it.
  el.outside.focus()
  c.click('C2')
  expect(c.id).toBe('C2')
  el.remove()
})
