import type { Visibility } from '../../api/types'
import { cn } from '../ui/cn'
import { visibilityIcon, visibilityWord } from './visibility'

/** VisibilityIcon draws a drop's visibility as an image named by its word, with the word as its tooltip. */
export function VisibilityIcon({ visibility, className }: { visibility: Visibility; className?: string }) {
  const Icon = visibilityIcon[visibility]
  const word = visibilityWord[visibility]
  return (
    <span role="img" aria-label={word} title={word} className={cn('inline-grid shrink-0 place-items-center text-text-muted', className)}>
      <Icon aria-hidden="true" className="size-[13px]" />
    </span>
  )
}
