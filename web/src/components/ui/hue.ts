// A member's own colour for their initials (design-system.html, Avatars): one of a few hues that all
// carry white text, picked from the email so a person keeps theirs everywhere.
const HUES = ['#0F766E', '#BE185D', '#B45309', '#2563EB', '#4D7C0F', '#7C3AED', '#0E7490', '#9F1239', '#475569']
export function hueOf(key: string) {
  let h = 0
  for (const c of key) h = (h * 31 + c.charCodeAt(0)) >>> 0
  return HUES[h % HUES.length]
}
