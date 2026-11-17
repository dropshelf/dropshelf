import { expect, test } from 'vitest'
import { entriesOf } from './entries'

test('a comma closes any entry; a space, tab or new line closes only an address', () => {
  expect(entriesOf('a@x.com, b@y.com')).toEqual({ done: ['a@x.com'], rest: 'b@y.com' })
  expect(entriesOf('a@x.com b@y.com\nc@z.com\t')).toEqual({ done: ['a@x.com', 'b@y.com', 'c@z.com'], rest: '' })
  expect(entriesOf('Kari Nordmann')).toEqual({ done: [], rest: 'Kari Nordmann' })
  expect(entriesOf('Kari Nordmann,')).toEqual({ done: ['Kari Nordmann'], rest: '' })
  expect(entriesOf('  a@x.com  ')).toEqual({ done: ['a@x.com'], rest: '' })
})
