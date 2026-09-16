import { useState, type ReactNode } from 'react'
import { Link, useParams } from 'react-router'
import { ApiError, detailOf } from '../api/client'
import { useInstance, useMe, useSite } from '../api/queries'
import DeployForm from '../components/DeployForm'
import DropZone from '../components/DropZone'
import FailedCard from '../components/FailedCard'
import Progress from '../components/Progress'
import ResultCard from '../components/ResultCard'
import UnconfirmedCard from '../components/UnconfirmedCard'
import UnwatchedCard from '../components/UnwatchedCard'
import Button from '../components/ui/Button'
import { useDeployFlow } from '../hooks/useDeployFlow'
import type { Collection } from '../lib/collect'

/**
 * Update is the drop zone bound to one slug (spec 11): the name is fixed, the retention policy is not
 * asked for again, and the expiry clock restarts from this deploy. It runs the same flow as the home
 * page and renders the same outcomes, in the words an update rather than a first deploy calls
 * for.
 *
 * The heading is outside everything that can fail, so a reader who followed a link here is told which
 * site the page is about even when the site could not be read at all.
 */
export default function Update() {
  const { slug = '' } = useParams()
  const site = useSite(slug)
  const me = useMe()
  const instance = useInstance()
  const flow = useDeployFlow()
  const [collection, setCollection] = useState<Collection | null>(null)

  // Deploy another and Start over clear the files as well as the phase. Try again below deliberately
  // does not: the slug is locked and there is nothing in the form to change, so Try again can only
  // mean "send these same files again", and a re-drop plus a re-zip buys the reader nothing.
  function again() {
    setCollection(null)
    flow.reset()
  }

  let body: ReactNode
  if (site.isPending || me.isPending || instance.isPending) {
    body = <p role="status" className="text-muted">Loading</p>
  } else if (site.isError && site.error instanceof ApiError && site.error.status === 404) {
    // A 404 is not a failure to read, it is the answer: there is no live site with this name. The
    // server's problem document for it carries no detail, so the sentence is written here rather
    // than pasted from its title, and nothing offers to ask again, because asking again is what the
    // link at the top of the page is for.
    body = <p role="alert" className="text-red">There is no site called {slug}. It may have been deleted, or it may have expired.</p>
  } else if (site.isError) {
    body = (
      <div className="space-y-2">
        <p role="alert" className="text-red">This site could not be loaded. {detailOf(site.error)}</p>
        <Button variant="secondary" onClick={() => void site.refetch()}>Try again</Button>
      </div>
    )
  } else if (me.isError || instance.isError) {
    body = <p role="alert" className="text-red">Your account could not be loaded.</p>
  } else if (!(me.data.admin || site.data.owner.id === me.data.id)) {
    body = <p role="alert" className="text-red">Only the owner or an admin can update {slug}.</p>
  } else {
    let card
    if (flow.phase.name === 'done') {
      card = <ResultCard site={flow.phase.site} deploy={flow.phase.deploy} warnings={flow.phase.warnings} onAgain={again} />
    } else if (flow.phase.name === 'failed') {
      card = <FailedCard title="The update failed" message={flow.phase.message} site={flow.phase.site} onRetry={flow.reset} />
    } else if (flow.phase.name === 'unconfirmed') {
      // recheck reads the phase it was called from, so it is called inline from the render that put
      // this card up rather than through a handler captured earlier. Try again keeps the files, the
      // same as a failure's does here: the slug is locked, so it can only mean these same files
      // again, and a redeploy that the server did take is refused with a conflict rather than
      // publishing twice.
      card = (
        <UnconfirmedCard
          reason={flow.phase.reason}
          accepted={flow.phase.accepted}
          slug={flow.phase.slug}
          redeploy={flow.phase.redeploy}
          lookup={flow.phase.lookup}
          onCheckAgain={() => void flow.recheck()}
          onRetry={flow.reset}
          onStartOver={again}
        />
      )
    } else if (flow.phase.name === 'unwatched') {
      // resume reads the phase it was called from, so it is called inline from the render that put
      // this card up rather than through a handler captured earlier.
      card = (
        <UnwatchedCard
          deploy={flow.phase.deploy}
          site={flow.phase.site}
          reason={flow.phase.reason}
          // What is carrying on in the meantime depends on there being something to carry on, which
          // is what the site the 202 described says. A site whose first deploy failed is being
          // updated by a reader retrying it, and there is no earlier version to promise them: what
          // its address serves until this deploy lands is the server's own holding page.
          meanwhile={
            flow.phase.site.currentDeploy
              ? 'Until it finishes, the site goes on serving the version it served before.'
              : 'Nothing was serving at that address before this deploy, so it shows a holding page until this one is live.'
          }
          onCheckAgain={() => void flow.resume()}
          onStartOver={again}
        />
      )
    } else if (flow.phase.name !== 'idle') {
      card = <Progress phase={flow.phase} onCancel={flow.canCancel ? flow.cancel : undefined} />
    } else if (collection) {
      card = (
        <DeployForm
          collection={collection}
          instance={instance.data}
          lockedSlug={slug}
          onDiscard={() => setCollection(null)}
          // visibility is dropped rather than passed on: a site's visibility belongs to the site and
          // is changed on its own page, so a redeploy never asks for one. The form still answers with
          // its default, which is why it is overwritten here rather than trusted to be ignored.
          onDeploy={(req) => void flow.start({ collection, ...req, visibility: undefined, redeploySlug: slug })}
        />
      )
    } else {
      card = <DropZone onCollect={setCollection} />
    }
    body = (
      <div className="space-y-4">
        {/* The second sentence is conditioned on there being a current deploy, the same way the
            failed and unwatched cards are: this page is offered for a site whose first deploy
            failed too, because retrying one is a reasonable thing to want, and such a site has no
            version that keeps serving. */}
        <p className="text-sm text-muted">
          Retention stays unchanged and the expiry clock restarts from this deploy.{' '}
          {site.data.currentDeploy
            ? 'The current version keeps serving until the new one is live.'
            : 'No deploy is serving yet, so the address shows a holding page until this one is live.'}
        </p>
        {card}
      </div>
    )
  }

  return (
    <div className="space-y-4">
      <p className="text-sm">
        <Link to="/" className="text-brand underline">Back to your sites</Link>
      </p>
      <h1 className="text-xl font-semibold">Update {slug}</h1>
      {body}
    </div>
  )
}
