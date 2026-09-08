import { useCallback, useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ApiError, api, upload } from '../api/client'
import { keys } from '../api/queries'
import type { Deploy, Site } from '../api/types'
import type { Collection } from '../lib/collect'
import { zipFiles } from '../lib/zip'

/**
 * Phase is what this flow knows. Its two endings after the server has accepted a deploy are
 * deliberately different things:
 *
 * - `failed` is the server saying so, a terminal status with the reason it recorded. It is also
 *   every refusal before the deploy existed at all, a zip that could not be built and an upload the
 *   server would not take.
 * - `unwatched` is this browser losing sight of a deploy the server owns. Nothing about the deploy
 *   is known, so nothing about it is claimed: the phase carries the id and the site the 202 gave and
 *   the reason the reading stopped, and `resume` watches that same deploy again.
 */
export type Phase =
  | { name: 'idle' }
  | { name: 'zipping'; done: number; total: number }
  | { name: 'uploading'; sent: number; total: number }
  | { name: 'publishing' }
  | { name: 'done'; deploy: Deploy; site: Site; warnings: string[] }
  | { name: 'failed'; message: string; site?: Site }
  | { name: 'unwatched'; deploy: Deploy; site: Site; warnings: string[]; reason: string }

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
 *
 * Watching a deploy can also stop without the deploy stopping, and that is the `unwatched` phase and
 * `resume`: publishing is the one part of the flow that carries on at the server whatever this
 * browser manages to read, so the flow keeps what it was given and offers to look again.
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

  // The phases a stray drop must not be allowed to destroy: the three running ones, and `unwatched`,
  // whose card holds the only copy of a deploy id the server has already accepted and that this
  // browser can no longer read. Losing the page loses that id.
  const guarded = phase.name === 'zipping' || phase.name === 'uploading' || phase.name === 'publishing' || phase.name === 'unwatched'
  useEffect(() => {
    if (!guarded) return
    // In each of those phases, neither page that runs a deploy shows a drop target, and the browser's
    // own default for a file dropped anywhere else is to navigate to it, which takes the page and
    // whatever it was holding with it. dragover has to be prevented as well, because its default is
    // what allows the drop at all. A drag that carries no files keeps its default, since dropping
    // text on a page is not a navigation.
    const stop = (e: DragEvent) => {
      if (Array.from(e.dataTransfer?.types ?? []).includes('Files')) e.preventDefault()
    }
    document.addEventListener('dragover', stop)
    document.addEventListener('drop', stop)
    return () => {
      document.removeEventListener('dragover', stop)
      document.removeEventListener('drop', stop)
    }
  }, [guarded])

  /**
   * run owns the controller, the phase guard and the two exits every task shares: a cancel, which
   * leaves nothing on screen, and a refusal, which is a failure with its own sentence. Both start
   * and resume go through it, so neither can leave a run going behind the other's phase.
   */
  const run = useCallback(async (task: (ac: AbortController, set: (p: Phase) => void) => Promise<void>) => {
    // Nothing in the dashboard starts a second deploy while one is running, and if something does
    // the older one is stopped rather than left uploading beside it. Every write is guarded by
    // ctl.current === ac, so the run that has just been superseded cannot report anything: its abort
    // arrives as a rejection one microtask later, by which time this run owns the phase.
    ctl.current?.abort()
    const ac = new AbortController()
    ctl.current = ac
    const set = (p: Phase) => {
      if (ctl.current === ac) setPhase(p)
    }
    try {
      await task(ac, set)
    } catch (e) {
      // A cancel is not a failure, and it is the one exit that leaves nothing on screen.
      if (isAbort(e)) set({ name: 'idle' })
      else set({ name: 'failed', message: messageOf(e) })
    } finally {
      // Only if this run still owns it: a newer run has already put its own controller here, and
      // clearing that one would leave its Cancel with nothing to abort.
      if (ctl.current === ac) ctl.current = null
    }
  }, [])

  /**
   * watch follows a deploy the server has accepted until it says what became of it. It has three
   * endings and only a cancel leaves through the caller: the deploy is a live site, the server
   * refused it, or this browser could not read it, which is `unwatched` and says nothing about the
   * deploy. A problem document is an answer to the request and is not repeated; a transport failure,
   * a 5xx and a gateway that answered with something else are worth asking again about.
   */
  const watch = useCallback(
    async (accepted: { deploy: Deploy; site: Site }, given: string[], ac: AbortController, set: (p: Phase) => void) => {
      // Copied on entry, because the superseded warning below is appended to it and resume hands
      // this the array off the phase it was rendered with, which is React state.
      const warnings = [...given]
      set({ name: 'publishing' })
      let deploy = accepted.deploy
      let failures = 0
      while (deploy.status === 'pending') {
        try {
          deploy = await api<Deploy>(`/api/v1/deploys/${encodeURIComponent(deploy.id)}?wait=${POLL_WAIT}`, { signal: ac.signal })
          failures = 0
        } catch (e) {
          if (isAbort(e)) throw e
          failures++
          if (!transient(e) || failures > POLL_RETRIES) {
            // The deploy is the server's and it is being published whether or not this browser can
            // still watch, so the id and the site are kept and no outcome is claimed.
            set({ name: 'unwatched', deploy, site: deploy.site ?? accepted.site, warnings, reason: messageOf(e) })
            return
          }
          await pause(POLL_PAUSE_MS * failures, ac.signal)
          continue
        }
        if (deploy.status === 'pending') await pause(POLL_PAUSE_MS, ac.signal)
      }
      // The deploy is terminal, so whatever the reader does next is looking at a changed list, and
      // at a site whose current deploy is no longer the one the detail cache holds. The detail is
      // keyed differently from the lists, so it is invalidated by name alongside them: without it
      // the update page goes on reading the site as it was before this deploy, which is how a
      // retried first deploy that has just gone live ends up under a sentence saying nothing is
      // serving. The name comes off the 202, which carries the site for a new deploy and an update
      // alike, so one key covers both. Both are invalidated for every terminal status, including a
      // failure: this flow does not know what the server recorded against the site, and the cost of
      // being wrong the other way is a page describing a deploy that is gone.
      void qc.invalidateQueries({ queryKey: ['sites'] })
      void qc.invalidateQueries({ queryKey: keys.site(accepted.site.slug) })
      if (deploy.status === 'live' || deploy.status === 'superseded') {
        if (deploy.status === 'superseded') warnings.push('Another deploy of this site has already replaced this one, so the site serves the newer version.')
        // The site on the poll's answer is the one the server built from the flip; the 202's own copy
        // is the fallback for a status that carries none.
        set({ name: 'done', deploy, site: deploy.site ?? accepted.site, warnings })
      } else {
        // failed carries the server's own sentence. Anything else is a status this dashboard does not
        // know: the loop above ends on it rather than polling for a pending it will never see again,
        // and it is reported as it stands.
        set({ name: 'failed', message: deploy.error || `The deploy did not go live. The server reported it as ${deploy.status}.`, site: deploy.site ?? accepted.site })
      }
    },
    [qc],
  )

  const start = useCallback(
    (o: StartOptions) =>
      run(async (ac, set) => {
        const warnings: string[] = []
        if (o.collection.kind === 'files' && !o.collection.hasIndex) warnings.push('No index.html at the top level, so the site root answers 404.')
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
        await watch(accepted, warnings, ac, set)
      }),
    [run, watch],
  )

  /**
   * resume watches the deploy on screen again. It is the way out of `unwatched` and it is not a
   * second upload: the archive was accepted, so what is missing is the answer, not the files. From
   * any other phase there is nothing to resume and it does nothing.
   */
  const resume = useCallback(async () => {
    if (phase.name !== 'unwatched') return
    const { deploy, site, warnings } = phase
    await run((ac, set) => watch({ deploy, site }, warnings, ac, set))
  }, [phase, run, watch])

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
  return { phase, start, resume, cancel, reset, canCancel }
}
