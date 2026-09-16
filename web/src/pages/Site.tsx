import { useRef, useState } from 'react'
import { Link, useParams } from 'react-router'
import { ApiError, detailOf } from '../api/client'
import { useInstance, useMe, useSite } from '../api/queries'
import ExpiryMark from '../components/ExpiryMark'
import Comments from '../components/site/Comments'
import ReactionButtons from '../components/site/ReactionButtons'
import RenameDialog from '../components/site/RenameDialog'
import VersionsTable from '../components/site/VersionsTable'
import VisibilityPanel from '../components/site/VisibilityPanel'
import Button from '../components/ui/Button'
import { expiryOf, relative } from '../lib/expiry'

/**
 * Site is one site's page: its address, owner and expiry, and below that what can be done to it.
 * The management controls render for the owner and admins; everyone else who can see the site reads
 * the same page without them, which is the client half of the server's own split. The API answers
 * 404 for a site the caller may not see and 403 only for one they can see but may not manage, so a
 * reader who gets this far is a reader the site exists for, and the only question left is whether
 * the page should offer them a rename, a visibility, viewers or a publish, all four of which the
 * server would refuse.
 *
 * A site the reader may not see is that 404, which this page reports as a name that does not exist,
 * because to this reader that is what it is.
 */
export default function Site() {
  const { slug = '' } = useParams()
  const site = useSite(slug)
  const me = useMe()
  const instance = useInstance()
  const [renaming, setRenaming] = useState(false)
  // Where the focus goes when the dialog closes onto a page whose Rename button is no longer the
  // element that opened it, which is what a rename leaves behind: the heading is on screen in every
  // state this page has, and tabIndex -1 makes it a target for script without putting a heading into
  // the Tab order.
  const heading = useRef<HTMLHeadingElement>(null)

  if (site.isPending || me.isPending || instance.isPending) return <p role="status" className="text-muted">Loading</p>
  if (site.isError && site.error instanceof ApiError && site.error.status === 404) {
    return <p role="alert" className="text-red">There is no site called {slug} that you can see. It may have been deleted, expired, renamed or made private.</p>
  }
  if (site.isError) return <p role="alert" className="text-red">This site could not be loaded. {detailOf(site.error)}</p>
  if (me.isError || instance.isError) return <p role="alert" className="text-red">Your account could not be loaded.</p>

  const s = site.data
  const canManage = me.data.admin || s.owner.id === me.data.id
  const host = s.url.replace(/^https?:\/\//, '')
  return (
    <div className="space-y-8">
      <p className="text-sm">
        <Link to="/" className="text-brand underline">Back to your sites</Link>
      </p>
      <section className="space-y-2">
        <h1 ref={heading} tabIndex={-1} className="text-2xl font-semibold focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand">{s.slug}</h1>
        <p><a href={s.url} target="_blank" rel="noopener noreferrer" className="font-mono text-brand hover:underline">{host}</a></p>
        <p className="text-sm text-muted">
          Owned by {s.owner.name || s.owner.email}. <ExpiryMark expiry={expiryOf(s)} />
          {s.currentDeploy ? ` Last published ${relative(new Date(), new Date(s.currentDeploy.createdAt))}.` : ' Nothing is published yet.'}
        </p>
        {/* Reactions are for everyone who can see the site, so they sit above the manage-only row. */}
        <ReactionButtons site={s} />
        {canManage && (
          <div className="flex flex-wrap gap-2">
            <Button variant="secondary" onClick={() => setRenaming(true)}>Rename</Button>
            <Link to={`/sites/${encodeURIComponent(s.slug)}/update`} className="rounded-md border border-gray-300 px-3 py-1.5 text-sm font-medium hover:bg-gray-50">Upload a new version</Link>
          </div>
        )}
      </section>
      {canManage && <VisibilityPanel site={s} />}
      <VersionsTable slug={s.slug} siteUrl={s.url} canManage={canManage} keepHistory={instance.data.deploy.keepHistory} />
      <Comments site={s} me={me.data} />
      {canManage && <RenameDialog site={s} instance={instance.data} open={renaming} onClose={() => setRenaming(false)} fallbackFocus={heading} />}
    </div>
  )
}
