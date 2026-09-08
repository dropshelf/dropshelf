import { useEffect, useState } from 'react'

type Me = { email: string; name: string; admin: boolean }

// The first screen exists to prove the wiring end to end: the page can only name a user if the build
// was embedded, served from the control plane and answered by GET /api/v1/me. Task 4 replaces it.
export default function App() {
  const [me, setMe] = useState<Me | null>(null)
  const [status, setStatus] = useState<number | null>(null)
  useEffect(() => {
    fetch('/api/v1/me', { credentials: 'same-origin' })
      .then(async (r) => {
        setStatus(r.status)
        if (r.ok) setMe((await r.json()) as Me)
      })
      // 0 is no answer at all, which is what a server that is not running looks like from here.
      .catch(() => setStatus(0))
  }, [])
  return (
    <main className="mx-auto max-w-2xl p-8">
      <h1 className="text-2xl font-semibold">dropshelf</h1>
      {me ? <p className="mt-2 text-muted">Signed in as {me.name || me.email}</p> : <p className="mt-2 text-muted">Status {status ?? '...'}</p>}
    </main>
  )
}
