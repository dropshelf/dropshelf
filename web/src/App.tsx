import type { ReactNode } from 'react'
import { Link, Outlet, Route, Routes } from 'react-router'
import { ApiError } from './api/client'
import { useInstance, useMe } from './api/queries'
import Banner from './components/Banner'
import Header from './components/Header'
import Home from './pages/Home'
import Profile from './pages/Profile'
import SignedOut from './pages/SignedOut'
import Site from './pages/Site'
import Tokens from './pages/Tokens'
import Update from './pages/Update'

/**
 * whyNot turns a failed request into one sentence for the reader. A problem document's detail is
 * written to be shown, so it is preferred over the title, and a 503 gets a sentence of its own
 * because the store being unreachable is the server's problem and not the reader's.
 */
function whyNot(error: Error): string {
  if (!(error instanceof ApiError)) return `The server could not be reached: ${error.message}`
  if (error.status === 503) return error.problem.detail || 'The server cannot answer right now. Try again in a moment.'
  return error.problem.detail || error.problem.title
}

/**
 * signedOut is true for the one answer that means the session is gone. Both of the shell's requests
 * sit behind the same authenticator, so a session that ends between the two arrives as a 401 on
 * whichever answered second, and the reader still needs the sign-in screen. A 503 is never this: it
 * says the credential could not be checked, not that it was rejected, and offering to sign in would
 * send the reader round a loop that cannot end.
 */
function signedOut(error: Error | null): boolean {
  return error instanceof ApiError && error.status === 401
}

/** Failure is the screen for an answer the reader can do nothing about except ask for it again. */
function Failure({ children, onRetry }: { children: ReactNode; onRetry: () => void }) {
  return (
    <main className="mx-auto max-w-md px-4 py-24 text-center">
      <p role="alert" className="text-red">{children}</p>
      <button type="button" onClick={onRetry} className="mt-6 rounded-md bg-brand px-4 py-2 text-white">
        Try again
      </button>
    </main>
  )
}

function Shell() {
  const me = useMe()
  const instance = useInstance()
  // One handler for both failures, so a page where neither request landed recovers in one click.
  const retry = () => {
    if (me.isError) void me.refetch()
    if (instance.isError) void instance.refetch()
  }
  if (signedOut(me.error) || signedOut(instance.error)) return <SignedOut />
  if (me.isError) return <Failure onRetry={retry}>{whyNot(me.error)}</Failure>
  // The instance answer is where the retention presets, the custom-days ceiling, whether pinning is
  // offered, the upload limits and the token lifetimes come from. A shell rendered without it would
  // put those forms up with missing bounds, and the reader would meet this failure as a form that
  // refuses a valid value rather than as something to act on, so it is an error here instead.
  if (instance.isError) {
    return <Failure onRetry={retry}>The instance settings could not be loaded. {whyNot(instance.error)}</Failure>
  }
  if (me.isPending || instance.isPending) {
    return <p role="status" className="p-8 text-muted">Loading</p>
  }
  return (
    <div className="min-h-full">
      <Header user={me.data} authProvider={instance.data.authProvider} />
      {instance.data.authProvider === 'none' && <Banner />}
      <main className="mx-auto max-w-5xl px-4 py-6">
        <Outlet />
      </main>
    </div>
  )
}

export default function App() {
  return (
    <Routes>
      <Route element={<Shell />}>
        <Route index element={<Home />} />
        <Route path="tokens" element={<Tokens />} />
        <Route path="sites/:slug" element={<Site />} />
        <Route path="sites/:slug/update" element={<Update />} />
        <Route path="users/:id" element={<Profile />} />
        <Route
          path="*"
          element={
            <p className="text-muted">
              Nothing here. <Link to="/" className="text-brand underline">Back to your sites</Link>
            </p>
          }
        />
      </Route>
    </Routes>
  )
}
