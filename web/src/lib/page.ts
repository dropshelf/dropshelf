/** The API's limits on a drop's name and description, in characters (design 2026-10-18 section 2). */
export const NAME_LIMIT = 120
export const DESCRIPTION_LIMIT = 1000

const READ_BYTES = 64 * 1024

/** clean drops control characters (the API refuses them), collapses whitespace, trims, and cuts to limit characters. */
function clean(s: string, limit: number): string {
  // eslint-disable-next-line no-control-regex
  const out = s.replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, '').split(/\s+/).filter(Boolean).join(' ')
  return out.length > limit ? Array.from(out).slice(0, limit).join('').trim() : out
}

/**
 * pageMeta reads what a page says about itself, the way the server does for a version going live:
 * the first title and the first meta description of the first 64 KB, whitespace collapsed, cut to
 * the field limits. The deploy dialog prefills Name and Description with it, so what the person
 * sees is what the drop gets.
 */
export function pageMeta(html: string): { title: string; description: string } {
  const head = html.length > READ_BYTES ? html.slice(0, READ_BYTES) : html
  const doc = new DOMParser().parseFromString(head, 'text/html')
  // The head only, as the server reads it: a title inside an SVG in the body is not the page's.
  const title = clean(doc.head?.querySelector('title')?.textContent ?? '', NAME_LIMIT)
  const meta = Array.from(doc.head?.querySelectorAll('meta') ?? []).find((m) => (m.getAttribute('name') ?? '').toLowerCase() === 'description')
  const description = clean(meta?.getAttribute('content') ?? '', DESCRIPTION_LIMIT)
  return { title, description }
}
