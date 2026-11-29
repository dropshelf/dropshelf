import { expect, test } from 'vitest'
import type { Comment, Owner, Reaction } from '../api/types'
import { REACTIONS, glyphOf, reactedBy, reactionLabel, toggled, type ReactionName } from './reactions'

const me: Owner = { id: 'ME', email: 'me@example.com', name: 'Me' }
const ada: Owner = { id: 'ADA', email: 'ada@example.com', name: 'Ada' }
const ben: Owner = { id: 'BEN', email: 'ben@example.com', name: 'Ben' }
const zed: Owner = { id: 'ZED', email: 'zed@example.com', name: '' }

const rx = (emoji: ReactionName, by: Owner[], extra: Partial<Reaction> = {}): Reaction => ({ emoji, count: by.length, mine: by.some((p) => p.id === me.id), by, ...extra })

function comment(id: string, reactions: Reaction[], replies: Comment[] = []): Comment {
  return {
    id, author: ada, body: 'hi', createdAt: '2026-11-10T10:00:00Z', parentId: null, replies, version: null, resolved: null,
    via: null, anchor: null, number: null, editedAt: null, changeRequest: false, mentions: [], reactions,
  }
}

test('the eight, in the picker order, with their glyphs and names', () => {
  expect(REACTIONS.map((r) => r.name)).toEqual(['thumbsup', 'heart', 'laugh', 'tada', 'surprised', 'eyes', 'pray', 'rocket'])
  expect(REACTIONS.map((r) => r.glyph).join('')).toBe('👍❤️😂🎉😮👀🙏🚀')
  expect(REACTIONS.map((r) => r.label)).toEqual(['thumbs up', 'heart', 'laughing', 'party', 'surprised', 'eyes', 'thanks', 'rocket'])
  expect(glyphOf('tada')).toBe('🎉')
  expect(glyphOf('smile')).toBe('smile')
})

test('who reacted: you first, names, then a count past three', () => {
  expect(reactedBy(rx('thumbsup', [me]), me.id)).toBe('You reacted with 👍')
  expect(reactedBy(rx('tada', [ada, me]), me.id)).toBe('You and Ada reacted with 🎉')
  expect(reactedBy(rx('heart', [ada, ben, zed]), me.id)).toBe('Ada, Ben and zed@example.com reacted with ❤️')
  expect(reactedBy(rx('heart', [ada, ben, zed], { count: 4 }), me.id)).toBe('Ada, Ben and 2 others reacted with ❤️')
  expect(reactedBy(rx('heart', [me, ada, ben], { count: 5 }), me.id)).toBe('You, Ada and 3 others reacted with ❤️')
})

test('a pill is named with its count and what pressing it does', () => {
  expect(reactionLabel(rx('thumbsup', [me, ada]))).toBe('👍 2, you reacted. Press to take yours back.')
  expect(reactionLabel(rx('thumbsup', [ada, ben]))).toBe('👍 2. Press to react with thumbs up.')
})

test('adding keeps the picker order', () => {
  const c = toggled(comment('C1', [rx('thumbsup', [ada]), rx('rocket', [ben])]), 'C1', 'tada', true, me)
  expect(c.reactions.map((r) => r.emoji)).toEqual(['thumbsup', 'tada', 'rocket'])
  expect(c.reactions[1]).toEqual({ emoji: 'tada', count: 1, mine: true, by: [me] })
})

test('adding to an emoji others gave raises its count and puts you last', () => {
  const c = toggled(comment('C1', [rx('heart', [ada])]), 'C1', 'heart', true, me)
  expect(c.reactions).toEqual([{ emoji: 'heart', count: 2, mine: true, by: [ada, me] }])
})

test('taking back your last one removes it; taking back yours leaves the others', () => {
  expect(toggled(comment('C1', [rx('tada', [me])]), 'C1', 'tada', false, me).reactions).toEqual([])
  expect(toggled(comment('C1', [rx('tada', [ada, me])]), 'C1', 'tada', false, me).reactions).toEqual([{ emoji: 'tada', count: 1, mine: false, by: [ada] }])
})

test('ten names at most, the count keeps going', () => {
  const ten = Array.from({ length: 10 }, (_, i) => ({ id: `U${i}`, email: `u${i}@example.com`, name: `U${i}` }))
  const c = toggled(comment('C1', [rx('heart', ten)]), 'C1', 'heart', true, me)
  expect(c.reactions[0].count).toBe(11)
  expect(c.reactions[0].by).toHaveLength(10)
  expect(c.reactions[0].mine).toBe(true)
})

test('a reply is changed in its thread, and nothing else is', () => {
  const reply = { ...comment('R1', []), parentId: 'C1' }
  const c = comment('C1', [rx('eyes', [ada])], [reply])
  const out = toggled(c, 'R1', 'pray', true, me)
  expect(out.reactions).toEqual(c.reactions)
  expect(out.replies[0].reactions).toEqual([{ emoji: 'pray', count: 1, mine: true, by: [me] }])
  expect(toggled(c, 'NOPE', 'pray', true, me)).toBe(c)
})

test('you are named first even when you are past the ten people the server lists', () => {
  const ten = Array.from({ length: 10 }, (_, i) => ({ id: `U${i}`, email: `u${i}@example.com`, name: `U${i}` }))
  expect(reactedBy(rx('heart', ten, { count: 12, mine: true }), me.id)).toBe('You, U0 and 10 others reacted with ❤️')
  expect(reactedBy(rx('heart', [ada, ben, zed], { count: 4 }), me.id)).toBe('Ada, Ben and 2 others reacted with ❤️')
  expect(reactedBy(rx('heart', [ada, ben], { count: 3 }), me.id)).toBe('Ada, Ben and 1 other reacted with ❤️')
})

test('a toggle that changes nothing gives back the same thread', () => {
  const c = comment('C1', [rx('heart', [me])])
  expect(toggled(c, 'C1', 'heart', true, me)).toBe(c)
  expect(toggled(c, 'C1', 'tada', false, me)).toBe(c)
})
