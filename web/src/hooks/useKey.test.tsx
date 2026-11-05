import React from 'react'
import { fireEvent, render, screen } from '@testing-library/react'
import { expect, test, vi } from 'vitest'
import { useKey } from './useKey'

function Probe({ onN, onB }: { onN: () => void; onB: () => void }) {
  useKey('n', onN)
  useKey('b', onB, { meta: true })
  return (
    <div>
      <input aria-label="Search" />
      <textarea aria-label="Comment" />
      <div contentEditable aria-label="Editor" role="textbox" tabIndex={0} />
      <button type="button">Plain</button>
    </div>
  )
}

test('fires outside text fields and not inside them', () => {
  const onN = vi.fn()
  render(<Probe onN={onN} onB={() => {}} />)
  fireEvent.keyDown(document.body, { key: 'n' })
  expect(onN).toHaveBeenCalledTimes(1)
  fireEvent.keyDown(screen.getByRole('button', { name: 'Plain' }), { key: 'N' })
  expect(onN).toHaveBeenCalledTimes(2)
  fireEvent.keyDown(screen.getByLabelText('Search'), { key: 'n' })
  fireEvent.keyDown(screen.getByLabelText('Comment'), { key: 'n' })
  fireEvent.keyDown(screen.getByLabelText('Editor'), { key: 'n' })
  expect(onN).toHaveBeenCalledTimes(2)
})

test('a plain key ignores modifiers, and a meta key matches cmd or ctrl, even in a field', () => {
  const onN = vi.fn()
  const onB = vi.fn()
  render(<Probe onN={onN} onB={onB} />)
  fireEvent.keyDown(document.body, { key: 'n', metaKey: true })
  expect(onN).not.toHaveBeenCalled()
  fireEvent.keyDown(document.body, { key: 'b' })
  expect(onB).not.toHaveBeenCalled()
  fireEvent.keyDown(document.body, { key: 'b', ctrlKey: true })
  fireEvent.keyDown(screen.getByLabelText('Search'), { key: 'b', metaKey: true })
  expect(onB).toHaveBeenCalledTimes(2)
})

test('a plain key does nothing while a modal dialog is open, unless the handler is scoped to it', () => {
  const onN = vi.fn()
  const onInside = vi.fn()
  function Scoped() {
    const ref = React.useRef<HTMLDivElement>(null)
    useKey('n', onN)
    useKey('n', onInside, { within: ref })
    return (
      <div role="dialog" aria-modal="true" ref={ref}>
        <button type="button">In</button>
      </div>
    )
  }
  render(<Scoped />)
  fireEvent.keyDown(screen.getByRole('button', { name: 'In' }), { key: 'n' })
  expect(onN).not.toHaveBeenCalled()
  expect(onInside).toHaveBeenCalledTimes(1)
})

test('a key already handled, repeated, or typed in a menu is left alone', () => {
  const onN = vi.fn()
  render(
    <>
      <Probe onN={onN} onB={() => {}} />
      <div role="menu">
        <div role="menuitem" tabIndex={-1}>
          Item
        </div>
      </div>
    </>,
  )
  const prevented = new KeyboardEvent('keydown', { key: 'n', bubbles: true, cancelable: true })
  prevented.preventDefault()
  document.body.dispatchEvent(prevented)
  fireEvent.keyDown(document.body, { key: 'n', repeat: true })
  fireEvent.keyDown(screen.getByRole('menuitem'), { key: 'n' })
  expect(onN).not.toHaveBeenCalled()
})
