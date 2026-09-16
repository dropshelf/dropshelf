import { Link } from 'react-router'
import type { Owner, Site, User } from '../api/types'
import { expiryOf, relative } from '../lib/expiry'
import { formatBytes, formatCount } from '../lib/format'
import ExpiryMark from './ExpiryMark'
import ReactionButtons from './site/ReactionButtons'
import Button from './ui/Button'

// The columns that are a measurement rather than a sentence never wrap: "Expires in 7 days" broken
// over two lines is what a squeezed table does to them, and the wrapper's overflow-x is there to
// scroll instead. The site and owner columns are left to wrap, because they are the long ones and a
// long slug should not push everything else off the screen.
const cell = 'whitespace-nowrap py-2 pr-3 text-sm'
const action = 'rounded-md border border-gray-300 px-2 py-1 text-sm font-medium hover:bg-gray-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand'

type Props = {
  site: Site
  me: User
  showOwner: boolean
  onRetention: (s: Site) => void
  onDelete: (s: Site) => void
  onDisableOwner: (o: Owner) => void
}

/**
 * SiteRow is one line of spec 11's list: the address as a link, the owner when an admin is looking at
 * everyone's sites, the size and file count of what is serving, the expiry with spec 18's levels, how
 * long ago the last deploy was, and the three things the owner or an admin can do to it.
 *
 * Every action names its object. Ten rows otherwise announce ten buttons called "Delete" with nothing
 * to tell them apart, which is the canonical failure of the accessibility rule this plan is written
 * under; the visible words stay short because the column is narrow.
 */
export default function SiteRow({ site, me, showOwner, onRetention, onDelete, onDisableOwner }: Props) {
  const host = site.url.replace(/^https?:\/\//, '')
  const canManage = me.admin || site.owner.id === me.id
  const dep = site.currentDeploy

  return (
    <tr className="border-t border-gray-100">
      <td className="px-3 py-2">
        <a href={site.url} target="_blank" rel="noopener noreferrer" className="font-mono text-sm text-brand hover:underline">
          {host}
        </a>
        {/* Everyone who can see the row can open the page: the versions, the owner and the expiry
            are a read, and the page itself withholds what only a manager may do. */}
        <Link to={`/sites/${encodeURIComponent(site.slug)}`} aria-label={`Details of ${site.slug}`} className="ml-2 text-xs text-brand underline">
          Details
        </Link>
      </td>
      {showOwner && (
        <td className={cell}>
          <Link to={`/users/${encodeURIComponent(site.owner.id)}`} className="text-brand underline">{site.owner.email}</Link>
          {/* Hidden on the admin's own rows: the server refuses to disable the caller, and offering
              an action that cannot succeed is worse than not offering it. */}
          {me.admin && site.owner.id !== me.id && (
            <button type="button" aria-label={`Disable user ${site.owner.email}`} className="ml-2 text-xs text-red underline" onClick={() => onDisableOwner(site.owner)}>
              Disable user
            </button>
          )}
        </td>
      )}
      {/* A site with no current deploy is not a site that is publishing: a first deploy that failed
          leaves exactly this row too, and nothing in a Site says which of the two it is. So the row
          says what it knows, once, and the size and last-deploy cells stay blank, which is honest. */}
      <td className={`${cell} text-muted`}>{dep ? formatBytes(dep.totalBytes) : ''}</td>
      <td className={`${cell} text-muted`}>{dep ? formatCount(dep.fileCount, 'file') : 'No deploy serving yet'}</td>
      <td className={cell}>
        <ExpiryMark expiry={expiryOf(site)} />
      </td>
      <td className={`${cell} text-muted`}>{dep ? relative(new Date(), new Date(dep.createdAt)) : ''}</td>
      {/* Every reader who can see the row can react to it, manager or not, which is why this cell is
          outside the canManage branch below. */}
      <td className={cell}>
        <ReactionButtons site={site} />
      </td>
      <td className="whitespace-nowrap py-2 pr-3 text-right">
        {canManage && (
          <div className="flex justify-end gap-1">
            <Link to={`/sites/${encodeURIComponent(site.slug)}/update`} aria-label={`Update ${site.slug}`} className={action}>
              Update
            </Link>
            <Button variant="secondary" aria-label={`Retention for ${site.slug}`} onClick={() => onRetention(site)}>
              Retention
            </Button>
            <Button variant="secondary" aria-label={`Delete ${site.slug}`} onClick={() => onDelete(site)}>
              Delete
            </Button>
          </div>
        )}
      </td>
    </tr>
  )
}
