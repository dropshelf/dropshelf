/**
 * entriesOf splits what is in the invite field into the entries it closes and the text still being
 * typed. A comma closes the entry before it, whatever it is; a space, a tab or a new line closes it
 * only when it looks like an address (it has an @), so "Kari Nordmann" can still be typed to search
 * the members by name. A pasted list, separated by commas, spaces or lines, becomes pills at once.
 */
export function entriesOf(v: string): { done: string[]; rest: string } {
  const parts = v.split(/([,\s]+)/)
  const done: string[] = []
  let current = ''
  for (let i = 0; i < parts.length - 1; i += 2) {
    const entry = current + parts[i]
    if (parts[i + 1].includes(',') || entry.includes('@')) {
      if (entry.trim()) done.push(entry.trim())
      current = ''
    } else current = entry + parts[i + 1]
  }
  return { done, rest: (current + parts[parts.length - 1]).trimStart() }
}
