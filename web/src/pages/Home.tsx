import { useState } from 'react'
import { useSearchParams } from 'react-router'
import { useInstance, useMe } from '../api/queries'
import DeployForm from '../components/DeployForm'
import DropZone from '../components/DropZone'
import FailedCard from '../components/FailedCard'
import Progress from '../components/Progress'
import ResultCard from '../components/ResultCard'
import SitesList from '../components/SitesList'
import UnconfirmedCard from '../components/UnconfirmedCard'
import UnwatchedCard from '../components/UnwatchedCard'
import { useDeployFlow } from '../hooks/useDeployFlow'
import type { Collection } from '../lib/collect'

/**
 * Home is the deploy screen (spec 11): a drop zone, the form a drop turns into, the three phases of
 * a running deploy, and the result. One of those four is on screen at a time, because they are one
 * conversation and not four panels. Below it is the list of sites, which the header's own switch
 * turns into the admin view of everyone's.
 */
export default function Home() {
  const instance = useInstance()
  const me = useMe()
  const [params] = useSearchParams()
  const flow = useDeployFlow()
  const [collection, setCollection] = useState<Collection | null>(null)

  // Deploy another starts over from nothing, which is what a finished deploy leaves the reader
  // wanting. Try again below is deliberately not this: it keeps the files, because the likeliest
  // failures are a name the server refused and a limit it enforces, and both are answered by
  // changing something in the same form rather than by dropping the folder again.
  function again() {
    setCollection(null)
    flow.reset()
  }

  let card
  if (flow.phase.name === 'done') card = <ResultCard site={flow.phase.site} deploy={flow.phase.deploy} warnings={flow.phase.warnings} onAgain={again} />
  else if (flow.phase.name === 'failed') card = <FailedCard title="The deploy failed" message={flow.phase.message} site={flow.phase.site} onRetry={flow.reset} />
  else if (flow.phase.name === 'unconfirmed') {
    // recheck reads the phase it was called from, so it is called inline from the render that put
    // this card up rather than through a handler captured earlier. Try again is flow.reset, the same
    // as a failure's: it keeps the files and puts the form back, because the name is the thing the
    // reader may want to change before sending them a second time.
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
    // resume reads the phase it was called from, so it is called inline from the render that put this
    // card up rather than through a handler captured earlier.
    card = (
      <UnwatchedCard
        deploy={flow.phase.deploy}
        site={flow.phase.site}
        reason={flow.phase.reason}
        onCheckAgain={() => void flow.resume()}
        onStartOver={again}
      />
    )
  } else if (flow.phase.name !== 'idle') card = <Progress phase={flow.phase} onCancel={flow.canCancel ? flow.cancel : undefined} />
  else if (collection && instance.data) {
    card = <DeployForm collection={collection} instance={instance.data} onDiscard={() => setCollection(null)} onDeploy={(req) => void flow.start({ collection, ...req })} />
  } else card = <DropZone onCollect={setCollection} disabled={!instance.data} />

  return (
    <div className="space-y-8">
      <section aria-label="Deploy">{card}</section>
      {/* all is gated on admin as well as on the parameter: the server refuses ?all=true from anyone
          else with a 403, so a non-admin who types it into the address bar is shown their own sites
          rather than an error about a view they were never offered. */}
      <section aria-label="Sites">{me.data && <SitesList all={params.get('all') === 'true' && me.data.admin} me={me.data} />}</section>
    </div>
  )
}
