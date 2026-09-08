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

const grouped = new Intl.NumberFormat('en-US')

/** formatCount groups thousands and adds a plural s to anything that is not exactly one. */
export function formatCount(n: number, noun: string): string {
  return `${grouped.format(n)} ${noun}${n === 1 ? '' : 's'}`
}
