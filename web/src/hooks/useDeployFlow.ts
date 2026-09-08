import { useCallback, useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ApiError, api, upload } from '../api/client'
import type { Deploy, Site } from '../api/types'
import type { Collection } from '../lib/collect'
import { zipFiles } from '../lib/zip'

export type Phase =
  | { name: 'idle' }
  | { name: 'zipping'; done: number; total: number }
  | { name: 'uploading'; sent: number; total: number }
  | { name: 'publishing' }
  | { name: 'done'; deploy: Deploy; site: Site; warnings: string[] }
  | { name: 'failed'; message: string; site?: Site }

export type StartOptions = { collection: Collection; slug: string; retention: string; redeploySlug?: string }

// One poll's own budget. The server bounds it by server.timeouts.longPollMax, 60s by default, and
// answers with whatever state the deploy is in when the wait is over, so this is the length of a
// single request and not a deadline for the deploy.
const POLL_WAIT = '25s'
// The pause between two polls. A server that answers a waiting request at once while the deploy is
// still pending is the case this is for: a draining replica does exactly that, so the connection
// closes inside its drain window, and without a pause the browser would poll as fast as the network
// allows. 250ms is what the server's own poll loop uses.
const POLL_PAUSE_MS = 250
// How many times a poll that could not be answered is repeated before the flow stops watching.
const POLL_RETRIES = 3

/**
 * isAbort recognises a cancellation by name rather than by class. A cancelled fetch rejects with the
 * DOMException of whichever realm implements fetch, which under the tests is Node's and not jsdom's,
 * and instanceof does not hold across realms.
 */
function isAbort(e: unknown): boolean {
  return (e as { name?: unknown } | undefined)?.name === 'AbortError'
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError) return e.problem.detail || e.problem.title
  const message = (e as { message?: unknown } | undefined)?.message
  return typeof message === 'string' && message !== '' ? message : String(e)
}

/**
 * transient says whether asking again could plausibly answer. A problem document the server wrote
 * about this deploy is an answer: a 404 for a deploy that does not exist and a 401 for a session
 * that has ended will say the same thing on the fourth attempt. A 5xx, a gateway that answered with
 * something else, and a request that never reached the server are all worth repeating.
 */
function transient(e: unknown): boolean {
  if (e instanceof ApiError) return e.status === 0 || e.status >= 500
  return true
}

function abortError(): DOMException {
  return new DOMException('The deploy was cancelled', 'AbortError')
}

/** pause waits, or rejects at once if the flow is cancelled while it does. */
function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) {
      reject(abortError())
      return
    }
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', onAbort)
      resolve()
    }, ms)
    function onAbort() {
      clearTimeout(timer)
      reject(abortError())
    }
    signal.addEventListener('abort', onAbort, { once: true })
  })
}

function newSitePath(slug: string, retention: string): string {
  const params = new URLSearchParams()
  // Both are left out when they are empty: the server generates a name and applies the instance's
  // default retention, and sending an empty value is not the same request.
  if (slug) params.set('slug', slug)
  if (retention) params.set('retention', retention)
  const qs = params.toString()
  return '/api/v1/sites' + (qs ? `?${qs}` : '')
}

/**
 * useDeployFlow drives spec 11's three phases. Zipping and uploading share one AbortController, so
 * Cancel ends whichever is running; publishing is not cancellable because the server has owned the
 * deploy since it answered 202 and there is no call to make it stop, so the hook keeps polling until
 * the deploy is terminal. The same controller is aborted when the hook unmounts, which is the one
 * case where the poll is dropped: nothing is left to show the answer to.
 */
export function useDeployFlow() {
  const [phase, setPhase] = useState<Phase>({ name: 'idle' })
  const ctl = useRef<AbortController | null>(null)
  const qc = useQueryClient()

  useEffect(
    () => () => {
      ctl.current?.abort()
      // Cleared as well as aborted: the run's own handlers land a microtask later, and the guard
      // below is what stops them writing a phase into a hook nobody is rendering any more.
      ctl.current = null
    },
    [],
  )

  const running = phase.name === 'zipping' || phase.name === 'uploading' || phase.name === 'publishing'
  useEffect(() => {
    if (!running) return
    // While a deploy runs, neither page that runs one shows a drop target, and the browser's own
    // default for a file dropped anywhere else is to navigate to it, which takes the page and the
    // deploy in flight with it. dragover has to be prevented as well, because its default is what
    // allows the drop at all. A drag that carries no files keeps its default, since dropping text
    // on a page is not a navigation.
    const stop = (e: DragEvent) => {
      if (Array.from(e.dataTransfer?.types ?? []).includes('Files')) e.preventDefault()
    }
    document.addEventListener('dragover', stop)
    document.addEventListener('drop', stop)
    return () => {
      document.removeEventListener('dragover', stop)
      document.removeEventListener('drop', stop)
    }
  }, [running])

  const start = useCallback(
    async (o: StartOptions) => {
      // Nothing in the dashboard starts a second deploy while one is running, and if something does
      // the older one is stopped rather than left uploading beside it. Every write below is guarded
      // by ctl.current === ac, so the run that has just been superseded cannot report anything: its
      // abort arrives as a rejection one microtask later, by which time this run owns the phase.
      ctl.current?.abort()
      const ac = new AbortController()
      ctl.current = ac
      const set = (p: Phase) => {
        if (ctl.current === ac) setPhase(p)
      }
      const warnings: string[] = []
      if (o.collection.kind === 'files' && !o.collection.hasIndex) warnings.push('No index.html at the top level, so the site root answers 404.')
      try {
        let body: Blob
        if (o.collection.kind === 'zip') {
          body = o.collection.file
        } else {
          const total = o.collection.files.length
          set({ name: 'zipping', done: 0, total })
          body = await zipFiles(o.collection.files, { signal: ac.signal, onProgress: (p) => set({ name: 'zipping', done: p.done, total: p.total }) })
        }
        set({ name: 'uploading', sent: 0, total: body.size })
        const path = o.redeploySlug ? `/api/v1/sites/${encodeURIComponent(o.redeploySlug)}/deploys` : newSitePath(o.slug, o.retention)
        const accepted = await upload({ path, body, signal: ac.signal, onProgress: (sent, total) => set({ name: 'uploading', sent, total }) })
        set({ name: 'publishing' })
        let deploy = accepted.deploy
        let failures = 0
        while (deploy.status === 'pending') {
          try {
            deploy = await api<Deploy>(`/api/v1/deploys/${encodeURIComponent(deploy.id)}?wait=${POLL_WAIT}`, { signal: ac.signal })
            failures = 0
          } catch (e) {
            if (isAbort(e) || !transient(e)) throw e
            failures++
            if (failures > POLL_RETRIES) {
              // The deploy itself is the server's, and a poll nobody could answer says nothing about
              // it. Giving up on watching is not the same as the deploy failing, so the sentence says
              // what the reader can still do about it.
              throw new Error(`The deploy was accepted but reading its progress failed: ${messageOf(e)}. Reload this page to see whether the site went live.`)
            }
            await pause(POLL_PAUSE_MS * failures, ac.signal)
            continue
          }
          if (deploy.status === 'pending') await pause(POLL_PAUSE_MS, ac.signal)
        }
        // The deploy is terminal, so whatever the reader does next is looking at a changed list.
        void qc.invalidateQueries({ queryKey: ['sites'] })
        if (deploy.status === 'live' || deploy.status === 'superseded') {
          if (deploy.status === 'superseded') warnings.push('Another deploy of this site has already replaced this one, so the site serves the newer version.')
          // The site on the poll's answer is the one the server built from the flip; the 202's own
          // copy is the fallback for a status that carries none.
          set({ name: 'done', deploy, site: deploy.site ?? accepted.site, warnings })
        } else {
          // failed carries the server's own sentence. Anything else is a status this dashboard does
          // not know: the loop above ends on it rather than polling for a pending it will never see
          // again, and it is reported as it stands.
          set({ name: 'failed', message: deploy.error || `The deploy did not go live. The server reported it as ${deploy.status}.`, site: deploy.site ?? accepted.site })
        }
      } catch (e) {
        // A cancel is not a failure, and it is the one exit that leaves nothing on screen.
        if (isAbort(e)) set({ name: 'idle' })
        else set({ name: 'failed', message: messageOf(e) })
      } finally {
        // Only if this run still owns it: a newer run has already put its own controller here, and
        // clearing that one would leave its Cancel with nothing to abort.
        if (ctl.current === ac) ctl.current = null
      }
    },
    [qc],
  )

  const cancel = useCallback(() => {
    ctl.current?.abort()
  }, [])

  // reset is Deploy another and Try again. It stops a run as well, so that a reset from a phase
  // this hook does not offer a Cancel in cannot leave one running behind an idle screen.
  const reset = useCallback(() => {
    ctl.current?.abort()
    setPhase({ name: 'idle' })
  }, [])

  const canCancel = phase.name === 'zipping' || phase.name === 'uploading'
  return { phase, start, cancel, reset, canCancel }
}
