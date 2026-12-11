import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useRef, useState } from 'react'
import { afterEach, expect, test, vi } from 'vitest'
import { renderApp } from '../../test/render'
import type { PickedPerson } from './useCommentDraft'
import { useMentions, withMentions } from './useMentions'

afterEach(() => {
  vi.unstubAllGlobals()
})

const kari = { id: 'K', email: 'kari@example.com', name: 'Kari' }
const kariN = { id: 'KN', email: 'kn@example.com', name: 'Kari Nordmann' }
const odd = { id: 'X', email: 'x@example.com', name: 'A. (B)+' }
const nameless = { id: 'E', email: 'e@example.com', name: '' }

/** marked renders body with its mentions and answers each picked-out piece with whose it is. */
function marked(body: string, mentions: (typeof kari)[]) {
  const { container } = render(<p>{withMentions(body, mentions, (o, text, key) => <b key={key} data-id={o.id}>{text}</b>)}</p>)
  return { text: container.textContent, marks: [...container.querySelectorAll('b')].map((b) => `${b.dataset.id}:${b.textContent}`) }
}

test('the longest name wins, and a name is picked out only as a whole name', () => {
  expect(marked('@Kari Nordmann and @Kari', [kari, kariN]).marks).toEqual(['KN:@Kari Nordmann', 'K:@Kari'])
  expect(marked("@Karin's and mail@Kari", [kari]).marks).toEqual([])
})

test('names with pattern characters, a person without a name, and a name twice', () => {
  const r = marked('@A. (B)+ asks @e@example.com, then @A. (B)+ again', [odd, nameless])
  expect(r.marks).toEqual(['X:@A. (B)+', 'E:@e@example.com', 'X:@A. (B)+'])
  expect(r.text).toBe('@A. (B)+ asks @e@example.com, then @A. (B)+ again')
})

/** Two boxes on one text, as the panel's box and the box at a spot are: each with its own @ list. */
function TwoBoxes({ shared }: { shared: boolean }) {
  const [text, setText] = useState('')
  const [picked, setPicked] = useState<PickedPerson[]>([])
  const a = useRef<HTMLTextAreaElement>(null)
  const b = useRef<HTMLTextAreaElement>(null)
  const store = shared ? { picked, setPicked } : undefined
  const first = useMentions('lunch', a, text, setText, [], store)
  const second = useMentions('lunch', b, text, setText, [], store)
  return (
    <div>
      <div className="relative">
        <textarea aria-label="First" ref={a} value={text} onChange={(e) => setText(e.target.value)} {...first.textareaProps} onKeyDown={first.onKeyDown} />
        {first.list}
      </div>
      <textarea aria-label="Second" ref={b} value={text} onChange={(e) => setText(e.target.value)} {...second.textareaProps} onKeyDown={second.onKeyDown} />
      {second.list}
      <output data-testid="first">{first.ids(text).join(',')}</output>
      <output data-testid="second">{second.ids(text).join(',')}</output>
      <button onClick={first.reset}>Reset</button>
    </div>
  )
}
function people() {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ items: [kari] }))))
}

test('with a store, two hooks on one text share who was picked', async () => {
  people()
  renderApp(<TwoBoxes shared />)
  await userEvent.type(screen.getByRole('textbox', { name: 'First' }), 'Ask @Ka')
  await userEvent.click(await screen.findByRole('option', { name: /Kari/ }))
  expect(screen.getByRole('textbox', { name: 'Second' })).toHaveValue('Ask @Kari ')
  expect(screen.getByTestId('first')).toHaveTextContent('K')
  expect(screen.getByTestId('second')).toHaveTextContent('K')
  // reset clears the store, for both.
  await userEvent.click(screen.getByRole('button', { name: 'Reset' }))
  expect(screen.getByTestId('first')).toHaveTextContent('')
  expect(screen.getByTestId('second')).toHaveTextContent('')
})

test('without a store it works as before: each hook knows only its own picks', async () => {
  people()
  renderApp(<TwoBoxes shared={false} />)
  await userEvent.type(screen.getByRole('textbox', { name: 'First' }), 'Ask @Ka')
  await userEvent.click(await screen.findByRole('option', { name: /Kari/ }))
  expect(screen.getByTestId('first')).toHaveTextContent('K')
  expect(screen.getByTestId('second')).toHaveTextContent('')
})

test('with a store, only the box being typed in shows the list', async () => {
  people()
  renderApp(<TwoBoxes shared />)
  await userEvent.type(screen.getByRole('textbox', { name: 'First' }), 'Ask @Ka')
  await screen.findByRole('option', { name: /Kari/ })
  await userEvent.type(screen.getByRole('textbox', { name: 'Second' }), 'r')
  await screen.findByRole('option', { name: /Kari/ })
  expect(screen.getAllByRole('listbox')).toHaveLength(1)
  expect(screen.getByRole('textbox', { name: 'Second' })).toHaveAttribute('aria-controls', screen.getByRole('listbox').id)
})
