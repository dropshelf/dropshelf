import { Users } from 'lucide-react'
import { detailOf } from '../../api/client'
import { useSourceMembers } from '../../api/connections'
import type { ConnectorSource } from '../../api/types'
import { plural } from '../../lib/connectors'
import { fold } from '../admin/fold'
import { dateWords } from '../admin/words'
import Avatar from '../ui/Avatar'
import { cn } from '../ui/cn'
import { DotWord, EmptyState, LoadFailed, SkeletonRows } from './bits'

const th = 'whitespace-nowrap px-3 py-2 font-medium'

/**
 * MembersTab names the members connected to an MCP server: each one's state, since when, and why
 * their connection needs a sign-in when it does. Only the member can connect or sign in again, on
 * their own Connections page, so nothing here is pressed.
 */
export default function MembersTab({ source }: { source: ConnectorSource }) {
  const list = useSourceMembers(source.id)
  const members = [...(list.data ?? [])].sort((a, b) => a.name.localeCompare(b.name))
  return (
    <div className="space-y-3">
      <p className="text-label text-text-muted empty:hidden">{list.data && members.length > 0 ? plural(members.length, 'member') : ''}</p>
      {list.isPending && <SkeletonRows label="Loading members" rows={3} />}
      {list.isError && <LoadFailed what="The members could not be loaded." detail={detailOf(list.error)} onRetry={() => void list.refetch()} />}
      {list.data && members.length === 0 && <EmptyState icon={<Users aria-hidden="true" />} title="Nobody has connected yet" help="Members connect on their Connections page." />}
      {members.length > 0 && (
        <div className={fold.wrap}>
          <table aria-label="Members" className={cn(fold.table, 'min-w-3xl')}>
            <thead className={fold.thead}>
              <tr>
                <th scope="col" className={th}>Member</th>
                <th scope="col" className={th}>State</th>
                <th scope="col" className={th}>Connected since</th>
                <th scope="col" className={th}>Last error</th>
              </tr>
            </thead>
            <tbody className={fold.tbody}>
              {members.map((m) => (
                <tr key={m.id} className={fold.row}>
                  <td className={cn('px-3 py-1.5', fold.main)}>
                    <span className="flex items-center gap-2.5">
                      <Avatar name={m.name || m.email} email={m.email} userId={m.id} size={28} />
                      <span className="min-w-0">
                        <span className="block truncate text-label font-medium">{m.name || m.email}</span>
                        <span className="block truncate text-xs text-text-muted">
                          {m.email}
                          {m.disabled && ' · Disabled'}
                        </span>
                      </span>
                    </span>
                  </td>
                  <td className={cn('px-3 py-1.5', fold.end)}>
                    {m.state === 'connected' ? <DotWord tone="success">Connected</DotWord> : <DotWord tone="warning">Sign-in ran out</DotWord>}
                  </td>
                  <td className={cn('px-3 py-1.5 text-label whitespace-nowrap', fold.meta)}>
                    <span className={fold.onPhone}>Since </span>
                    <span title={m.connectedAt}>{dateWords(m.connectedAt)}</span>
                  </td>
                  <td className={cn('max-w-[320px] px-3 py-1.5 text-label text-danger', m.lastError ? cn(fold.meta, '@max-[720px]:max-w-none @max-[720px]:basis-full') : fold.hide)}>{m.lastError && <span className="block truncate" title={m.lastError}>{m.lastError}</span>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
