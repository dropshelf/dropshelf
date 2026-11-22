import { ArrowLeft, Link2Off } from 'lucide-react'
import { useContext, useLayoutEffect, type ReactElement, type ReactNode } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { NotFoundShown } from './notFoundShown'
import { FrameColumn, StatusCircle } from './signin/SignInFrame'
import Button from './ui/Button'
import { buttonClass } from './ui/buttonClass'
import { cn } from './ui/cn'

const heading = 'text-xl leading-7 font-semibold tracking-[-.015em] text-balance outline-none'
const code = 'font-mono text-[.9em] font-medium tracking-[-.02em] text-text'

type Props =
  | { what?: 'page' | 'member' }
  | {
      what: 'drop'
      /** The address the viewer was opened at, named in the line. */
      slug: string
      /** The page the viewer opened over, for the action's words: "Back to Home". */
      backTo: string
      onBack: () => void
      /** wrapTitle makes the heading the window's title, which the viewer's dialog is named by. */
      wrapTitle?: (heading: ReactElement) => ReactNode
    }

/**
 * NotFound is what an address with nothing behind it renders (design/components/not-found.md): the
 * sign-in screen's column inside the shell, with the empty state's circle, one heading, one line,
 * the address as it was typed, and Go to Home. Go back is offered only when the previous entry is
 * Dropshelf's own, so it never leaves the app.
 *
 * The admin screens answer a member who is not an admin with exactly this, so that /admin/users reads
 * the same to them as any other address that is not there. Nothing here may depend on which address
 * it is beyond echoing it back: the breadcrumb and the tab title are the same for every address.
 *
 * what="member" is the profile of someone who is not there, with its own line. what="drop" is the
 * viewer's window for a drop the server answered 404 for, which means it does not exist or the
 * reader may not see it, and the line names both without saying which. It has no address chip (the
 * window's header shows it), no Go back, and its action closes the viewer back to the page behind.
 */
export default function NotFound(props: Props) {
  if (props.what === 'drop') {
    const h = (
      <h2 tabIndex={-1} className={heading}>
        Drop not found
      </h2>
    )
    return (
      <div className="flex flex-col items-center pt-8 pb-6">
        <FrameColumn className="max-w-[400px]">
          <Words
            title={props.wrapTitle ? props.wrapTitle(h) : h}
            line={
              <>
                There’s no drop called <code className={code}>{props.slug}</code> that you can see. It may have been deleted, expired or renamed, or it hasn’t been shared with
                you.
              </>
            }
          />
          <Button onClick={props.onBack} className="mt-6 w-full">
            Back to {props.backTo}
          </Button>
        </FrameColumn>
      </div>
    )
  }
  return <MissingPage member={props.what === 'member'} />
}

/** MissingPage is the page in the shell, for an address the app does not know and for a member who is not there. */
function MissingPage({ member }: { member: boolean }) {
  useDocumentTitle('Not found · Dropshelf')
  const location = useLocation()
  const navigate = useNavigate()
  // The breadcrumb says Not found for as long as this is on screen, set before the first paint.
  const shown = useContext(NotFoundShown)
  useLayoutEffect(() => {
    shown(true)
    return () => shown(false)
  }, [shown])
  const host = typeof window === 'undefined' ? '' : window.location.host
  // A direct load or a link from elsewhere starts at the "default" key, where Back would leave Dropshelf.
  const back = location.key !== 'default'

  return (
    // Centred in the page region on wider screens, with 64px to spare under it for the open-access
    // banner; on phones the column starts 56px under the header instead.
    <div className="flex flex-col items-center pt-8 pb-16 sm:min-h-[calc(100svh-14rem)] sm:justify-center sm:pt-12">
      <FrameColumn className="max-w-[400px]">
        <Words
          title={
            <h1 tabIndex={-1} className={heading}>
              Page not found
            </h1>
          }
          line={member ? 'There’s no member at this address. Check the link you followed, or start again from Home.' : 'There’s nothing at this address. Check it for a typo, or start again from Home.'}
        />
        <p className="mt-6 inline-block max-w-full rounded-md bg-sunken px-2.5 py-1 text-left font-mono text-xs leading-5 shadow-[inset_0_0_0_1px_var(--line)] [overflow-wrap:anywhere]">
          <span className="sr-only">Address: </span>
          <span className="text-text-muted">{host}</span>
          {location.pathname}
          {location.search}
        </p>
        <Link to="/" className={cn(buttonClass({ size: 'lg' }), 'mt-6 w-full no-underline')}>
          Go to Home
        </Link>
        {back && (
          <Button variant="ghost" onClick={() => void navigate(-1)} className="mt-2">
            <ArrowLeft aria-hidden="true" />
            Go back
          </Button>
        )}
      </FrameColumn>
    </div>
  )
}

/** Words are the object, the heading and the line, the part every Not found shares. */
function Words({ title, line }: { title: ReactNode; line: ReactNode }) {
  return (
    <>
      <div className="mb-6 flex justify-center">
        <StatusCircle>
          <Link2Off />
        </StatusCircle>
      </div>
      {title}
      <p className="mt-1.5 text-sm text-text-muted">{line}</p>
    </>
  )
}
