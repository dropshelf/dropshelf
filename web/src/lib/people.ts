import type { Owner } from '../api/types'

/** initialsOf is the first two letters of the name, or of the email when there is no name. */
export function initialsOf(name: string, email: string): string {
  return (name || email).slice(0, 2).toUpperCase()
}

/** firstName is what a chip calls a colleague: the first word of the name, else the email's local part. */
export function firstName(owner: Owner): string {
  return owner.name.split(' ')[0] || owner.email.split('@')[0]
}
