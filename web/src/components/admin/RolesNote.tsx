import type { AdminUser } from '../../api/types'

/**
 * RolesNote is How roles are set (design components/admin.md, Role): there is no route that changes a
 * role, so the page explains where one is set rather than offering a control that would be undone at
 * the member's next sign-in. A member is an admin when auth.admins lists their address, or when their
 * sign-in provider sends the configured claim, and dropshelf reads it again at every sign-in.
 */
export default function RolesNote({ id, user, self }: { id: string; user: AdminUser; self: boolean }) {
  const who = self ? 'yourself' : user.name || user.email
  const how = user.admin
    ? `To make ${who} a member, remove ${user.email} from auth.admins.emails and restart the server. It applies at their next sign-in. An admin through the claim stays one while their sign-in provider sends it.`
    : `To make ${who} an admin, add ${user.email} under auth.admins.emails and restart the server. It applies at their next sign-in.`
  return (
    <div id={id} className="mt-2 max-w-[64ch] space-y-2 rounded-card bg-sunken p-3.5 text-label">
      <p>
        Admins are listed in the configuration, under <code className="font-mono text-xs">auth.admins</code>, by address or by a claim from your sign-in provider. dropshelf reads it again at each sign-in, so a role can't be changed here.
      </p>
      <p>{how}</p>
      <pre aria-label="Where it is set" className="overflow-x-auto rounded-md bg-surface p-2.5 font-mono text-xs leading-5 shadow-[0_0_0_1px_var(--line)]">
        {`auth:\n  admins:\n    emails:\n      - ${user.email}`}
      </pre>
    </div>
  )
}
