import { expect, type APIRequestContext, type APIResponse, type Browser } from '@playwright/test'
import { login } from './auth'
import { baseURL } from './urls'

/**
 * write calls the control plane from a signed-in page's own session, as the dashboard does. The
 * Origin header is the control plane's own, because the API refuses a write without one (the CSRF
 * check security.spec.ts asserts from the other side), and the Content-Type is the body's.
 */
export function write(req: APIRequestContext, method: 'POST' | 'PATCH' | 'PUT' | 'DELETE', path: string, data?: Buffer | object, contentType = 'application/json'): Promise<APIResponse> {
  return req.fetch(`${baseURL}${path}`, { method, headers: { 'Content-Type': contentType, Origin: baseURL }, data })
}

/**
 * waitLive follows one deploy until it is live and fails the test with the server's own error if it
 * failed instead. The server holds each read for up to ten seconds while nothing changes, so twelve
 * reads are the minute this suite allows a deploy.
 */
export async function waitLive(req: APIRequestContext, deployId: string) {
  for (let i = 0; i < 12; i++) {
    const d = await (await req.get(`${baseURL}/api/v1/deploys/${deployId}?wait=10s`)).json()
    if (d.status === 'live') return
    if (d.status === 'failed') throw new Error(`deploy ${deployId} failed: ${d.error}`)
  }
  throw new Error(`deploy ${deployId} did not go live within a minute`)
}

/** waitDraft follows one deploy until it is a finished draft (ready). */
export async function waitDraft(req: APIRequestContext, deployId: string) {
  for (let i = 0; i < 12; i++) {
    const d = await (await req.get(`${baseURL}/api/v1/deploys/${deployId}?wait=10s`)).json()
    if (d.status === 'ready') return
    if (d.status === 'failed') throw new Error(`deploy ${deployId} failed: ${d.error}`)
  }
  throw new Error(`deploy ${deployId} did not finish within a minute`)
}

/**
 * createDrop puts a zip online as a new drop through the API and waits until it is live. It is for
 * the specs whose subject is not the dashboard's deploy flow, so a change to the drop zone does not
 * fail a test about editors, versions or the CSRF check. deploy.spec.ts drives that flow itself.
 * extra is more of the query string, such as retention=1d.
 */
export async function createDrop(req: APIRequestContext, slug: string, zip: Buffer, extra = '') {
  const res = await write(req, 'POST', `/api/v1/drops?type=site&slug=${slug}${extra ? `&${extra}` : ''}`, zip, 'application/zip')
  expect(res.status(), `creating ${slug}: ${await res.text()}`).toBe(202)
  await waitLive(req, (await res.json()).deploy.id)
}

/** deployVersion publishes a zip as the next version of an existing drop through the API and waits until it is live. */
export async function deployVersion(req: APIRequestContext, slug: string, zip: Buffer) {
  // A new version names the version it was built on: here, the live one.
  const drop = await (await req.get(`${baseURL}/api/v1/drops/${slug}`)).json()
  const base = drop.currentDeploy?.id ? `?base=${drop.currentDeploy.id}` : ''
  const res = await write(req, 'POST', `/api/v1/drops/${slug}/deploys${base}`, zip, 'application/zip')
  expect(res.status(), `deploying to ${slug}: ${await res.text()}`).toBe(202)
  await waitLive(req, (await res.json()).deploy.id)
}

/**
 * deleteDropIfPresent removes a drop this suite created and tolerates one that is already gone, so
 * it can be a teardown that runs whatever the tests did: the drop may have been deleted by the test
 * that was meant to, or never created at all because a failure came first. A suite that leaves a
 * drop behind when it fails, possibly kept forever, is one that gets less trustworthy the more it is
 * needed, since the stack is meant to stay up between runs.
 *
 * It signs in as the admin, who may delete any drop, and deletes through the API rather than the
 * dashboard: a teardown that depends on the dashboard's layout breaks with every redesign, and then
 * fails every spec that uses it for a reason that has nothing to do with what the spec tests. A 404
 * is the drop being gone already; any other answer fails, so a cleanup that did not happen says so.
 *
 * It works in a page of its own rather than a test's page, because a teardown runs after the last
 * test's context has gone.
 */
export async function deleteDropIfPresent(browser: Browser, slug: string) {
  const page = await browser.newPage()
  try {
    await login(page, 'admin@example.com')
    const res = await write(page.request, 'DELETE', `/api/v1/drops/${slug}`)
    expect([204, 404], `cleanup of ${slug} answered ${res.status()}`).toContain(res.status())
  } finally {
    await page.close()
  }
}
