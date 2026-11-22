import { ArrowUpRight, Clock, Loader2, LogOut } from 'lucide-react'
import { useEffect, useState, type MouseEvent } from 'react'
import SignInFrame, { Notice } from '../components/signin/SignInFrame'
import DropPicture from '../components/ui/DropPicture'
import { LogoMark } from '../components/ui/Logo'
import { buttonClass } from '../components/ui/buttonClass'
import { cn } from '../components/ui/cn'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { dropSlugOf, forgetSignOut, readArrival } from '../lib/arrival'

/**
 * SignedOut is the screen for a 401: Version D of the sign-in exploration, state-led
 * (design/components/sign-in.md). The thing at the top says where you are going: the drop's own
 * picture and address when the address is a drop, the mark otherwise. A session that ended, or a
 * sign-out from this tab, adds one notice (lib/arrival.ts). The one action is a real link to the
 * server's sign-in, which hands the browser to the organisation's own sign-in page.
 *
 * It reads the browser's location, not the router's, because the server only accepts an absolute
 * same-origin return_to (ValidReturnTo in internal/auth/login.go).
 */
export default function SignedOut() {
  useDocumentTitle('Sign in · Dropshelf')
  // Read once: the sign-out flag is dropped right after, so a later render must not read it again.
  const [arrival] = useState(readArrival)
  useEffect(() => {
    if (arrival === 'signedOut') forgetSignOut()
  }, [arrival])

  const here = typeof window === 'undefined' ? null : window.location
  const returnTo = here?.href ?? '/'
  const slug = here ? dropSlugOf(here.pathname) : null

  // While the browser leaves for the organisation's sign-in, which can be slow, the link says so. A
  // page restored from the back-forward cache comes back with the link as it was left, so it resets.
  const [leaving, setLeaving] = useState(false)
  useEffect(() => {
    const reset = (e: PageTransitionEvent) => {
      if (e.persisted) setLeaving(false)
    }
    window.addEventListener('pageshow', reset)
    return () => window.removeEventListener('pageshow', reset)
  }, [])
  const go = (e: MouseEvent<HTMLAnchorElement>) => {
    if (leaving) e.preventDefault()
    else setLeaving(true)
  }

  const notice =
    arrival === 'signedOut' ? (
      <Notice icon={<LogOut aria-hidden="true" />}>You signed out on every device.</Notice>
    ) : arrival === 'ended' ? (
      <Notice icon={<Clock aria-hidden="true" />}>Your session ended. Sign in again to carry on where you were.</Notice>
    ) : null

  return (
    <SignInFrame
      hero={
        slug ? (
          // The drop's own picture, drawn from its address as its card draws it. Nothing is fetched,
          // so it shows nothing the address does not already say.
          <div className="w-full overflow-hidden rounded-card bg-surface text-left shadow-[0_0_0_1px_var(--line),var(--e1)]" data-testid="sign-in-destination">
            <DropPicture slug={slug} drift />
            <p className="truncate px-3 py-2.5 font-mono text-xs shadow-[inset_0_1px_0_var(--line)]">
              {slug}
              <span className="text-text-muted">.{here?.hostname}</span>
            </p>
          </div>
        ) : (
          <LogoMark size={64} />
        )
      }
      title={
        slug ? (
          <>
            Sign in to open <span className="font-mono text-lg font-medium tracking-[-0.02em]">{slug}</span>
          </>
        ) : (
          'Sign in to Dropshelf'
        )
      }
      line={slug ? 'You’ll come straight back to it.' : 'Use your organisation’s account to open and share drops.'}
      notice={notice}
      action={
        <a
          href={`/auth/login?return_to=${encodeURIComponent(returnTo)}`}
          onClick={go}
          aria-disabled={leaving || undefined}
          className={cn(buttonClass({ size: 'lg' }), 'w-full', leaving && 'cursor-progress')}
        >
          {leaving ? (
            <>
              <Loader2 aria-hidden="true" className="animate-spin motion-reduce:animate-none" />
              Opening sign-in…
            </>
          ) : (
            'Sign in'
          )}
        </a>
      }
      foot={
        <p className="mt-3 flex items-center justify-center gap-1.5 text-xs text-text-muted">
          <ArrowUpRight aria-hidden="true" className="size-3.5 shrink-0" />
          You’ll continue at your organisation’s sign-in.
        </p>
      }
    />
  )
}
