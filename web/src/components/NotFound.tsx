import { Link } from 'react-router'

/**
 * NotFound is what an address with nothing behind it renders. It is a component of its own because
 * the admin screens answer a member who is not an admin with exactly this, so that /admin/users reads
 * the same to them as any other address that is not there, rather than as a page they may not see.
 */
export default function NotFound() {
  return (
    <p className="text-muted-foreground">
      Nothing here. <Link to="/" className="text-brand underline">Back home</Link>
    </p>
  )
}
