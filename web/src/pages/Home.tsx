import { useState } from 'react'
import { useInstance } from '../api/queries'
import DeployForm from '../components/DeployForm'
import DropZone from '../components/DropZone'
import Progress from '../components/Progress'
import ResultCard from '../components/ResultCard'
import Button from '../components/ui/Button'
import { useDeployFlow } from '../hooks/useDeployFlow'
import type { Collection } from '../lib/collect'

/**
 * Home is the deploy screen (spec 11): a drop zone, the form a drop turns into, the three phases of
 * a running deploy, and the result. One of those four is on screen at a time, because they are one
 * conversation and not four panels. The list of sites below it is Task 8's.
 */
export default function Home() {
  const instance = useInstance()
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
  else if (flow.phase.name === 'failed') {
    // A redeploy that failed changed nothing: the site is serving what it served before, which is
    // the one thing the reader of this message needs to know. A first deploy that failed has a site
    // row with no live deploy behind it, so there is nothing to link to and nothing is said.
    const previous = flow.phase.site?.currentDeploy ? flow.phase.site : null
    card = (
      <div className="space-y-3 rounded-xl border border-red-200 bg-red-50 p-6">
        <div role="alert" className="space-y-1">
          <p className="font-medium text-red">The deploy failed</p>
          <p className="text-sm">{flow.phase.message}</p>
          {previous && (
            <p className="text-sm text-muted">
              The site is still serving its previous version:{' '}
              <a href={previous.url} target="_blank" rel="noopener noreferrer" className="break-all text-brand underline">{previous.url}</a>
            </p>
          )}
        </div>
        <Button variant="secondary" onClick={flow.reset}>Try again</Button>
      </div>
    )
  } else if (flow.phase.name === 'unwatched') {
    // Not a failure and not a result: the server took the deploy and this page stopped being able to
    // read it, so the card says that and nothing more. The deploy and the site are named because
    // they are how the reader goes and looks, and Check again asks about this same deploy rather
    // than sending the files a second time.
    const { deploy, site, reason } = flow.phase
    card = (
      <div className="space-y-3 rounded-xl border border-amber-200 bg-amber-50 p-6">
        <div role="alert" className="space-y-1">
          <p className="font-medium text-amber">Still publishing</p>
          <p className="text-sm">The server accepted this deploy and owns it from here. This page stopped being able to read how it is getting on: {reason}</p>
          <p className="text-sm text-muted">
            Deploy <span className="font-mono">{deploy.id}</span> of{' '}
            <a href={site.url} target="_blank" rel="noopener noreferrer" className="break-all text-brand underline">{site.url}</a>
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant="secondary" onClick={() => void flow.resume()}>Check again</Button>
          <Button variant="secondary" onClick={again}>Start over</Button>
        </div>
      </div>
    )
  } else if (flow.phase.name !== 'idle') card = <Progress phase={flow.phase} onCancel={flow.canCancel ? flow.cancel : undefined} />
  else if (collection && instance.data) {
    card = <DeployForm collection={collection} instance={instance.data} onDiscard={() => setCollection(null)} onDeploy={(req) => void flow.start({ collection, ...req })} />
  } else card = <DropZone onCollect={setCollection} disabled={!instance.data} />

  return (
    <div className="space-y-8">
      <section aria-label="Deploy">{card}</section>
      <section aria-label="Your sites">
        <h1 className="text-xl font-semibold">Your sites</h1>
      </section>
    </div>
  )
}
