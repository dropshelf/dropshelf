import type { ReactNode } from 'react'

/**
 * EmptyState is a page with nothing to show, in one card: a dashed border, a round icon in the
 * accent tint, the sentence, one line of help, and at most one way on. Your drops and Home show the
 * drop zone's hero instead.
 */
export default function EmptyState({ icon, title, text, action }: { icon: ReactNode; title: string; text: string; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-card border border-dashed border-input bg-card px-6 py-12 text-center">
      <span aria-hidden="true" className="grid size-10 place-items-center rounded-full bg-accent-soft text-brand [&>svg]:size-5">
        {icon}
      </span>
      <p className="text-base font-semibold">{title}</p>
      <p className="max-w-md text-sm text-muted-foreground">{text}</p>
      {action}
    </div>
  )
}
