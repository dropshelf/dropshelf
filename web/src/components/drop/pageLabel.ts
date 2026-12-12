const MAX = 24

/**
 * pageLabel is a page of the drop as a pin's chip names it: the page key, cut in the middle past 24
 * characters so both where it starts and where it ends can be read. By characters, not UTF-16 units,
 * so an emoji is never cut in half.
 */
export function pageLabel(key: string): string {
  const chars = Array.from(key)
  if (chars.length <= MAX) return key
  const head = Math.ceil((MAX - 1) / 2)
  const tail = MAX - 1 - head
  return `${chars.slice(0, head).join('')}…${chars.slice(chars.length - tail).join('')}`
}
