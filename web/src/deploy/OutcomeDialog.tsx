import Dialog from '../components/ui/Dialog'
import { useDeploy } from '../hooks/useDeploy'
import OutcomeCard from './OutcomeCard'

/**
 * OutcomeDialog gives the outcome card a window of its own, opened from the badge on a card or row
 * and from Details in the toast: for an upload whose drop is not in the listing, the only door there is.
 */
export default function OutcomeDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const p = useDeploy().phase
  if (p.name !== 'failed' && p.name !== 'unconfirmed' && p.name !== 'unwatched') return null
  const title = p.name === 'failed' ? 'The upload failed' : p.name === 'unwatched' ? 'Still publishing' : 'Not confirmed'
  return (
    <Dialog open={open} onOpenChange={onOpenChange} title={title} size="lg">
      <OutcomeCard onDone={() => onOpenChange(false)} />
    </Dialog>
  )
}
