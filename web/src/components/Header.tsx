import * as DropdownMenu from '@radix-ui/react-dropdown-menu'
import * as Switch from '@radix-ui/react-switch'
import { Link, useSearchParams } from 'react-router'
import type { Instance, User } from '../api/types'

const item = 'block w-full rounded px-2 py-1.5 text-left text-sm outline-none data-[highlighted]:bg-gray-100'

// The switch names itself with aria-label. Radix renders it as a button with no text of its own, and
// the label around it is not enough: the browser does associate the two, so clicking the words still
// toggles it, but a button's accessible name comes from its own contents or from an ARIA attribute,
// and this page's accessibility tree showed the switch unnamed until this was added. One constant, so
// the name and the visible words cannot drift apart.
const allSites = 'Show all sites'

export default function Header({ user, authProvider }: { user: User; authProvider: Instance['authProvider'] }) {
  const [params, setParams] = useSearchParams()
  const all = params.get('all') === 'true'
  const initials = (user.name || user.email).slice(0, 2).toUpperCase()
  // There is nothing to sign out of in none mode. Every request is the local admin, no cookie is
  // issued, and POST /auth/logout clears nothing and redirects to /, so the reader would press Sign
  // out and arrive back on the same page as the same person. The banner says the instance has no
  // sign-in; offering the other half of a pair that does not exist is what this hides.
  const canSignOut = authProvider !== 'none'

  function setAll(on: boolean) {
    const next = new URLSearchParams(params)
    if (on) next.set('all', 'true')
    else next.delete('all')
    setParams(next)
  }

  return (
    <header className="border-b border-gray-200 bg-white">
      <div className="mx-auto flex max-w-5xl items-center gap-4 px-4 py-3">
        <Link to="/" className="text-lg font-semibold">dropshelf</Link>
        <div className="flex-1" />
        {user.admin && (
          <label className="flex items-center gap-2 text-sm">
            <Switch.Root aria-label={allSites} checked={all} onCheckedChange={setAll} className="h-5 w-9 rounded-full bg-gray-300 data-[state=checked]:bg-brand">
              <Switch.Thumb className="block h-4 w-4 translate-x-0.5 rounded-full bg-white transition data-[state=checked]:translate-x-4" />
            </Switch.Root>
            {allSites}
          </label>
        )}
        <DropdownMenu.Root>
          <DropdownMenu.Trigger className="flex items-center gap-2 rounded-full border border-gray-200 px-2 py-1 text-sm" aria-label="Account menu">
            {/* The uploaded picture wins over the identity provider's, the same order the profile
                page uses, so the header does not go on showing the old one after an upload. */}
            {user.avatarUrl ?? user.picture ? (
              <img src={user.avatarUrl ?? user.picture} alt="" className="h-6 w-6 rounded-full" />
            ) : (
              <span aria-hidden="true" className="grid h-6 w-6 place-items-center rounded-full bg-brand text-xs text-white">{initials}</span>
            )}
            <span>{user.name || user.email}</span>
          </DropdownMenu.Trigger>
          <DropdownMenu.Portal>
            <DropdownMenu.Content align="end" className="min-w-44 rounded-md border border-gray-200 bg-white p-1 shadow-md">
              <DropdownMenu.Item asChild>
                <Link to={`/users/${encodeURIComponent(user.id)}`} className={item}>Profile</Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item asChild>
                <Link to="/tokens" className={item}>Tokens</Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item asChild>
                <a href="/docs" className={item}>Documentation</a>
              </DropdownMenu.Item>
              {/* A plain form post: the server clears both cookies and answers with a 303 the browser follows
                  to the identity provider's logout page. A fetch could not follow that redirect.
                  onSelect is prevented so the menu stays open until the navigation starts. Closing it
                  unmounts this portal, form included, and a submit button whose form has left the
                  document submits nothing: the item would look like it worked and post nothing at all. */}
              {canSignOut && (
                <>
                  <DropdownMenu.Separator className="my-1 h-px bg-gray-200" />
                  <form method="post" action="/auth/logout">
                    <DropdownMenu.Item asChild onSelect={(event) => event.preventDefault()}>
                      <button type="submit" className={item}>Sign out</button>
                    </DropdownMenu.Item>
                  </form>
                </>
              )}
            </DropdownMenu.Content>
          </DropdownMenu.Portal>
        </DropdownMenu.Root>
      </div>
    </header>
  )
}
