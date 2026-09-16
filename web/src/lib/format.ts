// Decimal units, because that is what a browser's download panel, macOS and the deploy limits in the
// API all mean by MB. GB is the last one on purpose: nothing the deploy limits allow reaches TB.
const units = ['B', 'kB', 'MB', 'GB']

/** formatBytes renders decimal units, whole bytes below 1 kB and one decimal above. */
export function formatBytes(n: number): string {
  if (n < 1000) return `${n} B`
  let v = n
  let i = 0
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000
    i++
  }
  return `${v.toFixed(1)} ${units[i]}`
}

const utf8 = new TextEncoder()

/**
 * byteLength counts a string the way the server counts it. Every text cap in this API is a storage
 * bound in bytes and not a typography rule, and Go's len() over a string is its UTF-8 bytes, so a
 * check written against JavaScript's own string length would count a Norwegian or a CJK comment short
 * and let a form say a body was fine that the server then refuses. One character is one to three
 * bytes here, and this is the only place that difference is resolved.
 */
export function byteLength(s: string): number {
  return utf8.encode(s).length
}

const grouped = new Intl.NumberFormat('en-US')

/** formatCount groups thousands and adds a plural s to anything that is not exactly one. */
export function formatCount(n: number, noun: string): string {
  return `${grouped.format(n)} ${noun}${n === 1 ? '' : 's'}`
}
