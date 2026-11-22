/**
 * queryBlock cuts one query's own block out of a version's _dropshelf/queries.yaml: the line that
 * names it under queries, and every line after it that is blank or indented deeper, with
 * the block's indent taken off. Trailing blank lines are dropped. It is undefined when the file has
 * no such query, which a hand-written file a parser would read differently can also cause.
 */
export function queryBlock(yaml: string, name: string): string | undefined {
  const lines = yaml.replace(/\r\n?/g, '\n').split('\n')
  const top = lines.findIndex((l) => /^queries\s*:\s*(#.*)?$/.test(l))
  if (top < 0) return undefined
  const key = new RegExp(`^(\\s+)(["']?)${escape(name)}\\2\\s*:(\\s|$)`)
  // The queries' names sit at the indent of the first line under queries that is not blank or a comment.
  let indent = -1
  for (let i = top + 1; i < lines.length; i++) {
    const l = lines[i]
    if (l.trim() === '' || l.trim().startsWith('#')) continue
    // The queries map ends at the next line that starts at the left edge.
    if (/^\S/.test(l)) return undefined
    const at = l.length - l.trimStart().length
    if (indent < 0) indent = at
    if (at !== indent || !key.test(l)) continue
    const out = [l.slice(indent)]
    for (let j = i + 1; j < lines.length; j++) {
      const n = lines[j]
      // A comment at the key's own indent or less belongs to what follows, as the next key does.
      if (n.trim() !== '' && n.length - n.trimStart().length <= indent) break
      out.push(n.slice(Math.min(indent, n.length - n.trimStart().length)))
    }
    while (out.length > 1 && out[out.length - 1].trim() === '') out.pop()
    return out.join('\n')
  }
  return undefined
}

function escape(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}
