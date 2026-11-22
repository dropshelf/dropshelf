import type { ReactNode } from 'react'

/**
 * EmptyState is a page with nothing to show, in v2's shape (design-system.html, Empty
 * states): an icon tile, the sentence, one line of help, and at most one way on. My drops and Home show the
 * drop zone's hero instead.
 */
export default function EmptyState({ icon, title, text, action }: { icon: ReactNode; title: string; text: string; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-1.5 px-6 py-16 text-center">
      <span aria-hidden="true" className="mb-2 grid size-10 place-items-center rounded-card bg-sunken text-text-muted shadow-[inset_0_0_0_1px_var(--line)] [&>svg]:size-[18px]">
        {icon}
      </span>
      <p className="text-base font-semibold">{title}</p>
      <p className="mb-2.5 max-w-md text-label text-text-muted">{text}</p>
      {action}
    </div>
  )
}
