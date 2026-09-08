import * as RD from '@radix-ui/react-dialog'
import { useRef, type ReactNode, type RefObject } from 'react'

/**
 * Dialog is the one modal shape: a titled panel that traps focus while it is up, closes on Escape or
 * a click outside, and gives focus back to whatever opened it. All three are Radix's, which is why
 * this wrapper exists rather than a hand-rolled overlay: they are the accessibility constraint the
 * whole dashboard is written under, and none of them is worth reimplementing per dialog.
 *
 * A description is always rendered, because a dialog with an aria-describedby pointing at nothing is
 * worse than none: when the caller has no sentence to add, the title stands in and is hidden.
 *
 * fallbackFocus is where the focus goes when the opener did not survive the dialog: what the caller
 * names has to be on screen in every case the dialog can end in, and only the caller knows that,
 * which is why this asks for it rather than guessing at a heading or a landmark of its own.
 */
export default function Dialog({
  open,
  onOpenChange,
  title,
  description,
  fallbackFocus,
  children,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
  title: string
  description?: string
  fallbackFocus?: RefObject<HTMLElement | null>
  children: ReactNode
}) {
  // Whatever held the focus when this dialog opened, so that closing it gives the focus back. Radix
  // restores to its own Trigger, and these dialogs have none: they are opened from a row by state,
  // so left to itself the focus would land nowhere and a keyboard reader would be returned to the
  // top of the document. It is read in the open handler below, which Radix fires while the opener
  // still has the focus, and not in an effect, by which time the panel holds it.
  const opener = useRef<HTMLElement | null>(null)

  return (
    <RD.Root open={open} onOpenChange={onOpenChange}>
      <RD.Portal>
        <RD.Overlay className="fixed inset-0 bg-black/30" />
        <RD.Content
          className="fixed left-1/2 top-1/2 max-h-[95vh] w-[28rem] max-w-[95vw] -translate-x-1/2 -translate-y-1/2 space-y-4 overflow-y-auto rounded-xl bg-white p-6 shadow-xl focus:outline-none"
          // The default is not prevented, so Radix goes on to move the focus into the panel, which
          // is the trap. This only records where it came from.
          onOpenAutoFocus={() => {
            opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
          }}
          onCloseAutoFocus={(event) => {
            // An opener that has gone with its row, which is what a delete leaves behind, is not
            // something Radix can be left to: with no Trigger it has nothing to restore to, so the
            // focus would land on document.body and a keyboard reader would be returned to the top
            // of the document. The caller's fallback is the answer, and a detached one is no answer
            // either, so it is checked too rather than trusted.
            const back = opener.current?.isConnected ? opener.current : fallbackFocus?.current
            if (!back?.isConnected) return
            event.preventDefault()
            back.focus()
          }}
        >
          <RD.Title className="text-lg font-semibold">{title}</RD.Title>
          {description ? <RD.Description className="text-sm text-muted">{description}</RD.Description> : <RD.Description className="sr-only">{title}</RD.Description>}
          {children}
        </RD.Content>
      </RD.Portal>
    </RD.Root>
  )
}
