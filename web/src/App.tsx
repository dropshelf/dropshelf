import { Link, Outlet, Route, Routes } from 'react-router'
import { ApiError } from './api/client'
import { useInstance, useMe } from './api/queries'
import Banner from './components/Banner'
import Header from './components/Header'
import Home from './pages/Home'
import SignedOut from './pages/SignedOut'
import Tokens from './pages/Tokens'
import Update from './pages/Update'

/**
 * whyNot turns a failed GET /api/v1/me into one sentence for the reader. A problem document's detail
 * is written to be shown, so it is preferred over the title, and a 503 gets a sentence of its own
 * because the store being unreachable is the server's problem and not the reader's.
 */
function whyNot(error: Error): string {
  if (!(error instanceof ApiError)) return `The server could not be reached: ${error.message}`
  if (error.status === 503) return error.problem.detail || 'The server cannot answer right now. Try again in a moment.'
  return error.problem.detail || error.problem.title
}

function Shell() {
  const me = useMe()
  const instance = useInstance()
  if (me.isPending) {
    return <p role="status" className="p-8 text-muted">Loading</p>
  }
  if (me.isError) {
    // A 401 is the only answer that means the session is gone. Anything else, a 503 from an
    // authentication outage most of all, is a server problem: offering to sign in would send the
    // reader round a loop that cannot end, because the credential was never rejected.
    if (me.error instanceof ApiError && me.error.status === 401) return <SignedOut />
    return (
      <main className="mx-auto max-w-md px-4 py-24 text-center">
        <p role="alert" className="text-red">{whyNot(me.error)}</p>
        <button type="button" onClick={() => void me.refetch()} className="mt-6 rounded-md bg-brand px-4 py-2 text-white">
          Try again
        </button>
      </main>
    )
  }
  return (
    <div className="min-h-full">
      <Header user={me.data} />
      {instance.data?.authProvider === 'none' && <Banner />}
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
        <Route path="sites/:slug/update" element={<Update />} />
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
