// Decimal units, because that is what a browser's download panel, macOS and the deploy limits in the
// API all mean by MB. GB is the last one on purpose: nothing the deploy limits allow reaches TB.
const units = ['B', 'kB', 'MB', 'GB']

/**
 * formatBytes renders decimal units, whole bytes below 1 kB and one decimal above, with a whole
 * number written plainly: "99 MB" and "1 GB", never "99.0 MB", which is how the design writes sizes.
 */
export function formatBytes(n: number): string {
  if (n < 1000) return `${n} B`
  let v = n
  let i = 0
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000
    i++
  }
  return `${v.toFixed(1).replace(/\.0$/, '')} ${units[i]}`
}

/**
 * formatBinary writes a size in the configuration's base, which is what a size beside a limit has to
 * use: 2^30 bytes against a 1 GB (2^30) limit is "1 GB of 1 GB", not "1.1 GB of 1 GB", and 1.06e9
 * bytes is "1010.9 MB of 1 GB", under the limit as it is. The units still read "MB" and "GB", as the
 * design asks. One decimal, no trailing .0.
 */
export function formatBinary(n: number): string {
  if (n < 1024) return `${n} B`
  let v = n
  let i = 0
  const names = ['B', 'kB', 'MB', 'GB']
  while (v >= 1024 && i < names.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(1).replace(/\.0$/, '')} ${names[i]}`
}

/**
 * formatLimit writes a configured limit the way the design does. Limits are configured in binary
 * units, and "1 GB" is what an operator set and what the interface says, never "1.1 GB" and never
 * "GiB". A limit that is not a whole binary unit is a size like any other.
 */
export function formatLimit(n: number): string {
  if (n !== 0 && n % 2 ** 30 === 0) return `${n / 2 ** 30} GB`
  if (n !== 0 && n % 2 ** 20 === 0 && n < 2 ** 30) return `${n / 2 ** 20} MB`
  return n >= 2 ** 20 ? formatBinary(n) : formatBytes(n)
}

// The configuration's units are binary, as internal/config's Bytes reads them, largest first.
const configUnits: [string, number][] = [
  ['GB', 2 ** 30],
  ['MB', 2 ** 20],
  ['KB', 2 ** 10],
]

/**
 * formatConfigBytes writes a size the way the configuration spells it, which is the way
 * internal/config's Bytes.String writes it back: whole binary units when exact, else the count. It is
 * not for display beside formatBytes, whose units are decimal; it is for the one place a reader types
 * a byte count an operator also writes in the configuration, where 5GB has to mean what it means
 * there, 5368709120.
 */
export function formatConfigBytes(n: number): string {
  for (const [suffix, size] of configUnits) {
    if (n !== 0 && n % size === 0) return `${n / size}${suffix}`
  }
  return String(n)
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

/**
 * charsOver is how many characters to take off the end of s for it to fit in max bytes: what a reader
 * can act on, where a byte count is not. Characters are code points, each one to four bytes.
 */
export function charsOver(s: string, max: number): number {
  let over = byteLength(s) - max
  if (over <= 0) return 0
  const chars = Array.from(s)
  let n = 0
  while (over > 0 && n < chars.length) over -= byteLength(chars[chars.length - 1 - n++])
  return n
}

const grouped = new Intl.NumberFormat('en-US')

/** formatCount groups thousands and adds a plural s to anything that is not exactly one. */
export function formatCount(n: number, noun: string): string {
  return `${grouped.format(n)} ${noun}${n === 1 ? '' : 's'}`
}

/** titleCountName is the words a title and its count are read as, "Drops, 12", with an optional tail; ui/TitleCount draws them. */
export function titleCountName(title: string, count: number, tail = ''): string {
  return `${title}, ${count.toLocaleString('en-GB')}${tail}`
}
