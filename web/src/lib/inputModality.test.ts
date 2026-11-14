import { afterEach, expect, test } from 'vitest'
import { trackInputModality } from './inputModality'

let stop = () => {}
afterEach(() => {
  stop()
  delete document.documentElement.dataset.input
})

test('a press marks pointer, the Tab key marks keyboard, and other keys change nothing', () => {
  stop = trackInputModality()
  const root = document.documentElement
  expect(root.dataset.input).toBeUndefined()
  document.dispatchEvent(new Event('pointerdown'))
  expect(root.dataset.input).toBe('pointer')
  // Escape closing the viewer, or an arrow key on a clicked tab, is not keyboard navigation.
  for (const key of ['Escape', 'ArrowRight', 'Enter', 'a']) document.dispatchEvent(new KeyboardEvent('keydown', { key }))
  expect(root.dataset.input).toBe('pointer')
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab' }))
  expect(root.dataset.input).toBe('keyboard')
  document.dispatchEvent(new Event('pointerdown'))
  expect(root.dataset.input).toBe('pointer')
})

test('stopping removes the listeners', () => {
  stop = trackInputModality()
  stop()
  document.dispatchEvent(new Event('pointerdown'))
  expect(document.documentElement.dataset.input).toBeUndefined()
})
