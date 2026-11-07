import { useState, type RefObject } from 'react'
import { detailOf } from '../api/client'
import { useAdminUsers, useTransferAll, useUpdateAdminUser } from '../api/queries'
import type { AdminUser, Owner, User } from '../api/types'
import AdminPage from '../components/AdminPage'
import DisableUserDialog from '../components/DisableUserDialog'
import TransferDialog from '../components/TransferDialog'
import Button from '../components/ui/Button'
import { relative } from '../lib/expiry'
import { Slot } from '../components/Slot'
import { formatBytes, formatCount } from '../lib/format'

const cell = 'whitespace-nowrap py-2 pr-3 text-sm'
const th = 'whitespace-nowrap py-2 pr-3 font-medium'

/** AdminUsers is the admin panel's members screen. */
export default function AdminUsers() {
  return <AdminPage title="Users">{(me, heading) => <Members me={me} heading={heading} />}</AdminPage>
}

/**
 * Members is every member with what they hold now and what an admin can do about them: disable or
 * re-enable, and move everything they own to someone else, which is offboarding. Live bytes are
 * decimal like every other size on the dashboard.
 *
 * The notice under the heading is a live region that is always in the page, so what an action did is
 * announced as well as shown: a disable leaves the row looking almost the same, and a transfer
 * changes two rows at once.
 */
function Members({ me, heading }: { me: User; heading: RefObject<HTMLHeadingElement | null> }) {
  const users = useAdminUsers()
  const enable = useUpdateAdminUser()
  const [disabling, setDisabling] = useState<Owner | null>(null)
  const [transferFrom, setTransferFrom] = useState<AdminUser | null>(null)
  const [notice, setNotice] = useState('')
  const now = new Date()

  return (
    <div className="space-y-3">
      <p role="status" className="text-sm">
        {notice}
      </p>
      {users.isPending && <p className="text-sm text-muted-foreground">Loading members</p>}
      {users.isError && (
        <div className="space-y-2 rounded-card border border-danger-line bg-danger-soft p-4">
          <p role="alert" className="text-sm text-danger">
            The members could not be loaded. {detailOf(users.error)}
          </p>
          <Button variant="outline" onClick={() => void users.refetch()}>
            Try again
          </Button>
        </div>
      )}
      {enable.isError && (
        <p role="alert" className="text-sm text-danger">
          {detailOf(enable.error)}
        </p>
      )}
      {users.data && (
        <div className="overflow-x-auto rounded-card border bg-card">
          <table className="w-full min-w-3xl text-left">
            <thead className="text-xs uppercase text-muted-foreground">
              <tr>
                <th scope="col" className="px-3 py-2 font-medium">Email</th>
                <th scope="col" className={th}>Name</th>
                <th scope="col" className={th}>Drops</th>
                <th scope="col" className={th}>Live bytes</th>
                <th scope="col" className={th}>Last login</th>
                <th scope="col" className={th}>State</th>
                <th scope="col" className={th}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {users.data.items.map((u) => (
                <tr key={u.id} className="border-t">
                  <td className="px-3 py-2 text-sm">{u.email}</td>
                  <td className="py-2 pr-3 text-sm">
                    {u.name}
                    {u.admin && <span className="ml-2 rounded bg-muted px-1.5 py-0.5 text-xs text-muted-foreground">Admin</span>}
                  </td>
                  <td className={cell}>
                    <span>{u.stats.drops}</span>
                    <Slot name="admin.user.drops" user={u} />
                  </td>
                  <td className={cell}>
                    <span>{formatBytes(u.stats.liveBytes)}</span>
                    <Slot name="admin.user.bytes" user={u} />
                  </td>
                  <td className={`${cell} text-muted-foreground`}>
                    <span title={u.lastLoginAt}>{relative(now, new Date(u.lastLoginAt))}</span>
                  </td>
                  <td className={cell}>{u.disabledAt ? <span className="text-danger">Disabled</span> : <span>Active</span>}</td>
                  <td className="whitespace-nowrap py-2 pr-3 text-right">
                    <div className="flex justify-end gap-1">
                      {/* The caller's own row offers neither: the server refuses a self-disable,
                          and offering an action that cannot succeed is worse than not offering it. */}
                      {u.id !== me.id &&
                        (u.disabledAt ? (
                          <Button
                            variant="outline"
                            aria-label={`Enable ${u.email}`}
                            disabled={enable.isPending}
                            onClick={() => enable.mutate({ id: u.id, body: { disabled: false } }, { onSuccess: () => setNotice(`${u.email} is enabled again.`) })}
                          >
                            Enable
                          </Button>
                        ) : (
                          <Button variant="outline" aria-label={`Disable ${u.email}`} onClick={() => setDisabling({ id: u.id, email: u.email, name: u.name })}>
                            Disable
                          </Button>
                        ))}
                      <Slot name="admin.user.actions" user={u} fallbackFocus={heading} />
                      {u.stats.drops > 0 && (
                        <Button variant="outline" aria-label={`Transfer all drops of ${u.email}`} onClick={() => setTransferFrom(u)}>
                          Transfer all
                        </Button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <DisableUserDialog
        owner={disabling}
        onClose={() => setDisabling(null)}
        onDisabled={(o) => setNotice(`${o.email} is disabled. Their drops stay up, and Transfer all moves them to someone else.`)}
        fallbackFocus={heading}
      />
      <TransferAllDialog
        from={transferFrom}
        users={users.data?.items ?? []}
        onClose={() => setTransferFrom(null)}
        onMoved={(moved, to) => setNotice(`Moved ${formatCount(moved, 'drop')} from ${transferFrom?.email ?? ''} to ${to.email}.`)}
        fallbackFocus={heading}
      />
    </div>
  )
}

/**
 * TransferAllDialog moves every live drop one member owns to another. The route takes the
 * recipient's id and an admin knows an address, so the address is looked up in the listing this
 * screen already holds, which is every member; an address that is not in it is no member, and is
 * said so here rather than sent.
 */
function TransferAllDialog({
  from,
  users,
  onClose,
  onMoved,
  fallbackFocus,
}: {
  from: AdminUser | null
  users: AdminUser[]
  onClose: () => void
  onMoved: (moved: number, to: AdminUser) => void
  fallbackFocus?: RefObject<HTMLElement | null>
}) {
  const transfer = useTransferAll()
  const [unknown, setUnknown] = useState(false)

  function close() {
    transfer.reset()
    setUnknown(false)
    onClose()
  }

  function submit(email: string) {
    if (!from) return
    const to = users.find((u) => u.email.toLowerCase() === email.toLowerCase())
    if (!to) {
      transfer.reset()
      setUnknown(true)
      return
    }
    setUnknown(false)
    transfer.mutate(
      { id: from.id, to: to.id },
      {
        onSuccess: (r) => {
          onMoved(r.moved.length, to)
          close()
        },
      },
    )
  }

  return (
    <TransferDialog
      open={from?.id ?? null}
      title={`Transfer all drops of ${from?.email ?? ''}`}
      description={`Every live drop ${from?.email ?? ''} owns goes to the new owner, whatever their own quota. A transfer that stops partway has moved the drops before it, and running it again finishes the job.`}
      pending={transfer.isPending}
      error={unknown ? 'No member has that address.' : transfer.isError ? detailOf(transfer.error) : ''}
      onSubmit={submit}
      onClose={close}
      fallbackFocus={fallbackFocus}
      exclude={from ? [from.email] : []}
    />
  )
}
