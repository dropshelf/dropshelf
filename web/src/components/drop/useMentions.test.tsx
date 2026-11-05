import { render } from '@testing-library/react'
import { expect, test } from 'vitest'
import { withMentions } from './useMentions'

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
