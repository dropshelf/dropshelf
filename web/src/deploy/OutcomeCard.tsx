import FailedCard from '../components/FailedCard'
import UnconfirmedCard from '../components/UnconfirmedCard'
import UnwatchedCard from '../components/UnwatchedCard'
import { useDeploy } from '../hooks/useDeploy'

/**
 * OutcomeCard is an upload's outcome with its doors: the failure and Try again, the unconfirmed
 * record with Check again, Try again and Start over, or the unwatched deploy with Check again. The
 * cards are the ones written against the server's actual guarantees; this only wires them to the
 * provider. It renders nothing while there is no outcome. onDone is called when a door leaves the
 * outcome behind (a dialog closes itself with it).
 */
export default function OutcomeCard({ onDone }: { onDone?: () => void }) {
  const d = useDeploy()
  const p = d.phase
  const leave = (fn: () => void) => () => {
    onDone?.()
    fn()
  }
  if (p.name === 'failed') return <FailedCard title="The upload failed" message={p.message} drop={p.drop} onRetry={leave(d.tryAgain)} />
  if (p.name === 'unconfirmed') {
    return (
      <UnconfirmedCard reason={p.reason} accepted={p.accepted} slug={p.slug} redeploy={p.redeploy} lookup={p.lookup} onCheckAgain={() => void d.recheck()} onRetry={leave(d.tryAgain)} onStartOver={leave(d.startOver)} onLeave={onDone} />
    )
  }
  if (p.name === 'unwatched') return <UnwatchedCard deploy={p.deploy} drop={p.drop} reason={p.reason} onCheckAgain={() => void d.resume()} onStartOver={leave(d.startOver)} />
  return null
}
