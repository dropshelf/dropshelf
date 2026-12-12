/** nameOf is a person's name, or their email when they have none. */
export const nameOf = (o: { name: string; email: string }) => o.name || o.email

/**
 * shortName is what the thread prints for a person (design-system.html, Comments): the first name and
 * the last name's initial, "Kari B.", the one name when there is only one, and the email when there is
 * none. Buttons and labels keep the full name.
 */
export function shortName(o: { name: string; email: string }): string {
  const parts = o.name.trim().split(/\s+/).filter(Boolean)
  if (parts.length === 0) return o.email
  if (parts.length === 1) return parts[0]
  return `${parts[0]} ${Array.from(parts[parts.length - 1])[0].toUpperCase()}.`
}
