import type { Comment, Owner, Reaction } from '../api/types'

/** ReactionName is one of the eight names the API takes, such as "thumbsup". */
export type ReactionName = Reaction['emoji']

/**
 * REACTIONS is the fixed set of emoji reactions on comments (design 2026-11-09), in the order the
 * picker shows them and every comment's reactions are drawn in, so a reaction never changes place.
 * The API sends and stores the name; the glyph is drawn here. label is the word a screen reader
 * hears in "React with thumbs up".
 */
export const REACTIONS: readonly { name: ReactionName; glyph: string; label: string }[] = [
  { name: 'thumbsup', glyph: '👍', label: 'thumbs up' },
  { name: 'heart', glyph: '❤️', label: 'heart' },
  { name: 'laugh', glyph: '😂', label: 'laughing' },
  { name: 'tada', glyph: '🎉', label: 'party' },
  { name: 'surprised', glyph: '😮', label: 'surprised' },
  { name: 'eyes', glyph: '👀', label: 'eyes' },
  { name: 'pray', glyph: '🙏', label: 'thanks' },
  { name: 'rocket', glyph: '🚀', label: 'rocket' },
]

const BY_LIMIT = 10
const find = (name: string) => REACTIONS.find((r) => r.name === name)

/** glyphOf is a reaction's emoji, or its name for one this app does not know. */
export function glyphOf(name: string): string {
  return find(name)?.glyph ?? name
}

const said = (p: Owner) => p.name || p.email

/**
 * reactedBy is a reaction's tooltip: who gave it, you first. "You and Ada reacted with 🎉"; past three
 * people, two names and a count, "Ada, Ben and 2 others reacted with ❤️".
 */
export function reactedBy(r: Reaction, meId: string): string {
  // mine, not by: the server lists ten people, and you may be the eleventh.
  const names = [...(r.mine ? ['You'] : []), ...r.by.filter((p) => p.id !== meId).map(said)]
  const glyph = glyphOf(r.emoji)
  if (r.count <= 3 && names.length === r.count) {
    const who = names.length === 1 ? names[0] : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
    return `${who} reacted with ${glyph}`
  }
  const head = names.slice(0, 2)
  const rest = r.count - head.length
  return `${head.join(', ')} and ${rest} other${rest === 1 ? '' : 's'} reacted with ${glyph}`
}

/** reactionLabel is a reaction pill's accessible name: the emoji, its count and what pressing does. */
export function reactionLabel(r: Reaction): string {
  const glyph = glyphOf(r.emoji)
  return r.mine ? `${glyph} ${r.count}, you reacted. Press to take yours back.` : `${glyph} ${r.count}. Press to react with ${find(r.emoji)?.label ?? r.emoji}.`
}

function withReaction(list: Reaction[], emoji: ReactionName, on: boolean, me: Owner): Reaction[] {
  const at = list.find((r) => r.emoji === emoji)
  if (on) {
    if (at?.mine) return list
    const next: Reaction = at
      ? { ...at, count: at.count + 1, mine: true, by: at.by.length < BY_LIMIT ? [...at.by, me] : at.by }
      : { emoji, count: 1, mine: true, by: [me] }
    const rest = list.filter((r) => r.emoji !== emoji)
    const order = (name: string) => REACTIONS.findIndex((r) => r.name === name)
    return [...rest, next].sort((a, b) => order(a.emoji) - order(b.emoji))
  }
  if (!at?.mine) return list
  if (at.count <= 1) return list.filter((r) => r !== at)
  return list.map((r) => (r === at ? { ...r, count: r.count - 1, mine: false, by: r.by.filter((p) => p.id !== me.id) } : r))
}

/**
 * toggled is a thread with your reaction added or taken back on the comment or reply with this id,
 * the way the server will answer it: the picker's order, you added last to who gave it, at most ten
 * names. It is the same object when nothing changes: the id is not in the thread, or the reaction is
 * already as asked.
 */
export function toggled(c: Comment, id: string, emoji: ReactionName, on: boolean, me: Owner): Comment {
  const apply = (x: Comment) => {
    const reactions = withReaction(x.reactions, emoji, on, me)
    return reactions === x.reactions ? x : { ...x, reactions }
  }
  if (c.id === id) return apply(c)
  const at = c.replies.findIndex((r) => r.id === id)
  if (at < 0) return c
  const reply = apply(c.replies[at])
  return reply === c.replies[at] ? c : { ...c, replies: c.replies.map((r, i) => (i === at ? reply : r)) }
}
