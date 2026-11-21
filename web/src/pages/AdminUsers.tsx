import { ArrowRightLeft, Filter, Search, UserCheck, UserX, Users } from 'lucide-react'
import { useId, useMemo, useRef, useState, type RefObject } from 'react'
import { detailOf } from '../api/client'
import { useAdminUsers, useBulkAdminUsers } from '../api/queries'
import type { AdminUser, User } from '../api/types'
import AdminPage from '../components/AdminPage'
import { Notice, RoleChip, SearchField, SelectionBar, StateWord, YouTag } from '../components/admin/bits'
import { barAction, disableConsequences, stoppedSentence, storage } from '../components/admin/words'
import { fold } from '../components/admin/fold'
import TransferForm from '../components/admin/TransferForm'
import MemberOverlay from '../components/admin/MemberOverlay'
import { useSelection } from '../components/admin/useSelection'
import { EmptyState, LoadFailed, SkeletonRows } from '../components/connectors/bits'
import { Slot } from '../components/Slot'
import Button from '../components/ui/Button'
import Checkbox from '../components/ui/Checkbox'
import Dialog from '../components/ui/Dialog'
import { Select } from '../components/ui/Input'
import { cn } from '../components/ui/cn'
import { relative } from '../lib/expiry'
import { formatCount } from '../lib/format'
import { rowKeys } from '../lib/connectors'

const th = 'whitespace-nowrap px-3 py-2 font-medium'
type Show = 'all' | 'admin' | 'off'

/** AdminUsers is the admin panel's members screen. */
export default function AdminUsers() {
  return <AdminPage title="Users">{(me, heading) => <Members me={me} heading={heading} />}</AdminPage>
}

const members = (n: number) => formatCount(n, 'member')

/**
 * Members is every member with what they hold now (design components/admin.md, Users): Show and a
 * search on the left, both in the browser because the route answers every member at once, a note
 * line with the counts, and a table whose rows hold facts and open the member's overlay, where every
 * action on one member lives. Rows can be selected for the actions that are safe to repeat over
 * several members, one request each: Disable…, Enable and Transfer all drops…. A role is never one of
 * them: there is no route that changes it.
 *
 * The notice under the note line is a live region that is always on the page, so what an action did
 * is announced as well as shown.
 */
function Members({ me, heading }: { me: User; heading: RefObject<HTMLHeadingElement | null> }) {
  const users = useAdminUsers()
  const bulk = useBulkAdminUsers()
  const [show, setShow] = useState<Show>('all')
  const [q, setQ] = useState('')
  const [openId, setOpenId] = useState<string | null>(null)
  const [notice, setNotice] = useState('')
  const [refusal, setRefusal] = useState('')
  // A question is asked about the members selected when it opened: the rows behind it change as the
  // batch runs, and the question must not change with them.
  const [asking, setAsking] = useState<null | { kind: 'disable' | 'transfer'; users: AdminUser[]; leftOut: number; includesYou: boolean }>(null)
  const showId = useId()
  const lastOpened = useRef<string | null>(null)
  const now = new Date()

  const all = useMemo(() => users.data?.items ?? [], [users.data])
  const needle = q.trim().toLowerCase()
  const list = all.filter((u) => (show === 'all' || (show === 'admin' ? u.admin : u.disabledAt !== null)) && (!needle || u.name.toLowerCase().includes(needle) || u.email.toLowerCase().includes(needle)))
  const sel = useSelection(
    list.map((u) => u.id),
    `${show}|${needle}`,
  )
  const chosen = sel.selected.map((id) => all.find((u) => u.id === id)).filter((u): u is AdminUser => !!u)
  const toDisable = chosen.filter((u) => u.id !== me.id && u.disabledAt === null)
  const toEnable = chosen.filter((u) => u.disabledAt !== null)
  const withDrops = chosen.filter((u) => u.stats.drops > 0)
  const busy = bulk.setDisabled.isPending || bulk.transferAll.isPending
  const filtered = show !== 'all' || needle !== ''
  const open = openId ? all.find((u) => u.id === openId) : undefined

  const note = filtered
    ? `${list.length === 1 ? '1 member matches' : `${list.length} members match`}${needle ? ` "${q.trim()}"` : ''}`
    : `${members(all.length)} · ${formatCount(all.filter((u) => u.admin).length, 'admin')} · ${all.filter((u) => u.disabledAt !== null).length} disabled`

  function say(text: string) {
    setRefusal('')
    setNotice(text)
  }

  function enableSelected() {
    const them = toEnable
    bulk.setDisabled.mutate(
      { users: them, disabled: false },
      {
        onSuccess: () => say(them.length === 1 ? `${them[0].email} is enabled again.` : `${members(them.length)} are enabled again.`),
        onError: (e) => setRefusal(stoppedSentence(e, them.length, (d, n) => (d ? `Enabled ${d} of ${members(n)}.` : 'Nobody was enabled.'))),
      },
    )
  }

  return (
    <div>
      <div className="flex flex-wrap items-center gap-2">
        <label htmlFor={showId} className="flex items-center gap-2 text-xs text-muted-foreground max-[640px]:flex-1">
          Show
          <Select id={showId} className="h-8 text-foreground max-[640px]:flex-1" value={show} onChange={(e) => setShow(e.target.value as Show)}>
            <option value="all">Everyone</option>
            <option value="admin">Admins</option>
            <option value="off">Disabled</option>
          </Select>
        </label>
        <SearchField label="Search members" value={q} onChange={setQ} className="w-64 max-[640px]:w-full" />
      </div>
      <p role="status" aria-label="Members shown" className="mt-3 text-xs text-muted-foreground">
        {users.data ? note : ''}
      </p>
      <Notice text={notice} alert={refusal} className="mt-3" />

      <div className="mt-4">
        {users.isPending && <SkeletonRows label="Loading members" rows={6} />}
        {users.isError && <LoadFailed what="The members could not be loaded." detail={detailOf(users.error)} onRetry={() => void users.refetch()} />}
        {users.data && list.length === 0 &&
          (needle ? (
            <EmptyState icon={<Search aria-hidden="true" />} title={`No members match "${q.trim()}"`} help="Search looks at names and addresses." action={<Button variant="outline" onClick={() => setQ('')}>Clear search</Button>} />
          ) : (
            <EmptyState
              icon={<Filter aria-hidden="true" />}
              title={show === 'off' ? 'No disabled members' : 'No members match this filter'}
              help={show === 'off' ? 'A disabled member shows here, with their drops, until someone moves them.' : 'Try Everyone.'}
              action={<Button variant="outline" onClick={() => setShow('all')}>Clear filter</Button>}
            />
          ))}
        {list.length > 0 && (
          <div className={fold.wrap}>
            <table aria-label="Members" className={cn(fold.table, 'min-w-[760px]')}>
              <thead className={fold.thead}>
                <tr>
                  <th scope="col" className="w-10 py-2 pr-0 pl-3">
                    <Checkbox label="Select all shown" hideLabel checked={sel.all} onCheckedChange={(on) => sel.setAll(on === true)} />
                  </th>
                  <th scope="col" className={th}>Member</th>
                  <th scope="col" className={cn(th, 'w-[120px]')}>Role</th>
                  <th scope="col" className={cn(th, 'w-[88px] text-right')}>Drops</th>
                  <th scope="col" className={cn(th, 'w-[104px] text-right')}>Storage</th>
                  <th scope="col" className={cn(th, 'w-[148px]')}>Last sign-in</th>
                  <th scope="col" className={cn(th, 'w-[120px]')}>State</th>
                </tr>
              </thead>
              <tbody className={fold.tbody}>
                {list.map((u) => {
                  const off = u.disabledAt !== null
                  const on = sel.has(u.id)
                  return (
                    <tr key={u.id} data-selected={on || undefined} className={cn(fold.row, fold.selectable, 'has-[:focus-visible]:outline-2 has-[:focus-visible]:-outline-offset-2 has-[:focus-visible]:outline-ring data-[selected]:bg-accent-soft', off && 'text-muted-foreground')}>
                      <td className={cn('py-1.5 pr-0 pl-3', fold.select)}>
                        <Checkbox label={`Select ${u.email}`} hideLabel checked={on} onClick={(e) => sel.toggle(u.id, !on, e.shiftKey)} className="relative z-10" />
                      </td>
                      <td className={cn('min-w-0 px-3 py-1.5', fold.main)}>
                        <span className="flex min-w-0 items-center">
                          <button
                            type="button"
                            data-member={u.id}
                            onKeyDown={rowKeys('data-member')}
                            onClick={() => {
                              lastOpened.current = u.id
                              setOpenId(u.id)
                            }}
                            className={cn("truncate text-left text-sm font-semibold outline-none after:absolute after:inset-0 after:content-['']", !off && 'text-foreground')}
                          >
                            {u.name || u.email}
                          </button>
                          {u.id === me.id && <YouTag />}
                        </span>
                        <span className="block truncate text-xs text-muted-foreground">{u.email}</span>
                      </td>
                      <td className={cn('px-3 py-1.5 text-sm', fold.meta)}>
                        <RoleChip admin={u.admin} />
                      </td>
                      <td className={cn('px-3 py-1.5 text-right text-sm whitespace-nowrap tabular-nums', fold.meta)}>
                        <span>{u.stats.drops}</span>
                        <span className={fold.onPhone}> {u.stats.drops === 1 ? 'drop' : 'drops'}</span>
                        <Slot name="admin.user.drops" user={u} />
                      </td>
                      <td className={cn('px-3 py-1.5 text-right text-sm whitespace-nowrap tabular-nums', fold.meta)}>
                        <span>{storage(u.stats.liveBytes)}</span>
                        <Slot name="admin.user.bytes" user={u} />
                      </td>
                      <td className={cn('px-3 py-1.5 text-sm whitespace-nowrap', fold.meta)}>
                        <span className={fold.onPhone}>Signed in </span>
                        <span title={u.lastLoginAt}>{relative(now, new Date(u.lastLoginAt))}</span>
                      </td>
                      <td className={cn('px-3 py-1.5 text-sm', fold.end)}>
                        <StateWord disabled={off} />
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
        {users.data && !filtered && all.length === 1 && all[0].id === me.id && (
          <div className="mt-4">
            <EmptyState icon={<Users aria-hidden="true" />} title="Only you so far" help="Members appear here after their first sign-in." />
          </div>
        )}
      </div>

      <SelectionBar count={sel.count} noun="member" onClear={sel.clear}>
        {toDisable.length > 0 && (
          <button
            type="button"
            className={barAction}
            disabled={busy}
            onClick={() => {
              // Enable shares this mutation and leaves its refusal on it, in the notice; the question opens clean.
              bulk.setDisabled.reset()
              setAsking({ kind: 'disable', users: toDisable, leftOut: chosen.length - toDisable.length, includesYou: chosen.some((u) => u.id === me.id) })
            }}
          >
            <UserX aria-hidden="true" />
            Disable…
          </button>
        )}
        {toEnable.length > 0 && (
          <button type="button" className={barAction} disabled={busy} onClick={enableSelected}>
            <UserCheck aria-hidden="true" />
            Enable
          </button>
        )}
        {withDrops.length > 0 && (
          <button type="button" className={barAction} disabled={busy} onClick={() => setAsking({ kind: 'transfer', users: withDrops, leftOut: 0, includesYou: false })}>
            <ArrowRightLeft aria-hidden="true" />
            Transfer all drops…
          </button>
        )}
      </SelectionBar>

      {asking?.kind === 'disable' && (
        <DisableMany
          users={asking.users}
          leftOut={asking.leftOut}
          includesYou={asking.includesYou}
          pending={bulk.setDisabled.isPending}
          error={bulk.setDisabled.error}
          onCancel={() => {
            bulk.setDisabled.reset()
            setAsking(null)
          }}
          onConfirm={() => {
            const them = asking.users
            bulk.setDisabled.mutate(
              { users: them, disabled: true },
              {
                onSuccess: () => {
                  setAsking(null)
                  say(them.length === 1 ? `${them[0].email} is disabled. Their drops stay up, and Transfer all moves them to someone else.` : `${members(them.length)} are disabled. Their drops stay up, and Transfer all moves them to someone else.`)
                },
              },
            )
          }}
          fallbackFocus={heading}
        />
      )}
      {asking?.kind === 'transfer' && (
        <TransferMany
          from={asking.users}
          users={all}
          pending={bulk.transferAll.isPending}
          serverError={bulk.transferAll.error}
          onCancel={() => {
            bulk.transferAll.reset()
            setAsking(null)
          }}
          onConfirm={(to) => {
            const them = asking.users
            bulk.transferAll.mutate(
              { from: them, to: to.id },
              {
                onSuccess: () => {
                  setAsking(null)
                  say(`Moved every drop of ${members(them.length)} to ${to.email}.`)
                },
              },
            )
          }}
          fallbackFocus={heading}
        />
      )}

      {open && (
        <MemberOverlay
          key={open.id}
          user={open}
          me={me}
          users={all}
          onClose={() => setOpenId(null)}
          onNotice={say}
          fallbackFocus={heading}
          returnFocus={() => (lastOpened.current ? document.querySelector<HTMLElement>(`[data-member="${CSS.escape(lastOpened.current)}"]`) : null) ?? heading.current}
        />
      )}
    </div>
  )
}

/**
 * DisableMany asks once for every selected member it can disable, naming the count and each address.
 * Your own row and members already disabled are left out, and it says so.
 */
function DisableMany({
  users,
  leftOut,
  includesYou,
  pending,
  error,
  onCancel,
  onConfirm,
  fallbackFocus,
}: {
  users: AdminUser[]
  leftOut: number
  includesYou: boolean
  pending: boolean
  error: Error | null
  onCancel: () => void
  onConfirm: () => void
  fallbackFocus: RefObject<HTMLElement | null>
}) {
  const others = leftOut - (includesYou ? 1 : 0)
  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o) onCancel()
      }}
      title={`Disable ${members(users.length)}`}
      description={disableConsequences}
      fallbackFocus={fallbackFocus}
      footer={
        <>
          <Button variant="outline" onClick={onCancel}>
            Cancel
          </Button>
          <Button variant="danger" loading={pending} onClick={onConfirm}>
            Disable {members(users.length)}
          </Button>
        </>
      }
    >
      <ul aria-label="Members to disable" className="max-h-60 overflow-auto text-sm">
        {users.map((u) => (
          <li key={u.id}>{u.email}</li>
        ))}
      </ul>
      {(includesYou || others > 0) && (
        <p className="text-sm text-muted-foreground">
          {[includesYou ? "You can't disable yourself, so you are left out." : '', others > 0 ? `${members(others)} already disabled ${others === 1 ? 'is' : 'are'} left out.` : ''].filter(Boolean).join(' ')}
        </p>
      )}
      {error && (
        <p role="alert" className="text-sm text-danger">
          {stoppedSentence(error, users.length, (d, n) => (d ? `Disabled ${d} of ${members(n)}.` : 'Nobody was disabled.'))}
        </p>
      )}
    </Dialog>
  )
}

/**
 * TransferMany moves every live drop of each selected member to one new owner, a transfer all per
 * member, in order. The address is looked up in the listing, which is every member; one nobody has,
 * or one of the selected members, is refused here rather than sent.
 */
function TransferMany({
  from,
  users,
  pending,
  serverError,
  onCancel,
  onConfirm,
  fallbackFocus,
}: {
  from: AdminUser[]
  users: AdminUser[]
  pending: boolean
  serverError: Error | null
  onCancel: () => void
  onConfirm: (to: AdminUser) => void
  fallbackFocus: RefObject<HTMLElement | null>
}) {
  const [local, setLocal] = useState('')
  const drops = from.reduce((n, u) => n + u.stats.drops, 0)
  const error =
    local ||
    (serverError ? stoppedSentence(serverError, from.length, (d, n) => (d ? `Moved the drops of ${d} of ${members(n)}.` : 'Nothing was moved.')) + ' Transfer again to finish.' : '')
  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o) onCancel()
      }}
      title={`Transfer all drops of ${members(from.length)}`}
      description={`Every live drop they own, ${formatCount(drops, 'drop')}, goes to the new owner, whatever that member's own limits. A transfer that stops partway has moved the drops before it, and running it again finishes the job.`}
      fallbackFocus={fallbackFocus}
    >
      <ul aria-label="Members whose drops move" className="max-h-40 overflow-auto text-sm">
        {from.map((u) => (
          <li key={u.id}>
            {u.email} <span className="text-muted-foreground">· {formatCount(u.stats.drops, 'drop')}</span>
          </li>
        ))}
      </ul>
      <TransferForm
        people={users}
        exclude={from.map((u) => u.email)}
        submitLabel="Transfer all"
        pending={pending}
        error={error}
        onCancel={onCancel}
        onSubmit={(email) => {
          const to = users.find((u) => u.email.toLowerCase() === email.toLowerCase())
          if (!to) return setLocal('No member has that address.')
          if (from.some((u) => u.id === to.id)) return setLocal(`${to.email} is one of the members whose drops move. Pick someone else.`)
          setLocal('')
          onConfirm(to)
        }}
      />
    </Dialog>
  )
}
