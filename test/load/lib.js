// Shared login, deploy and metric helpers for spec 15's acceptance gate. Both scripts obtain their
// credentials once in setup(): serve.js needs the visitor cookie, because a site host is behind the
// auth branch and the gate is meant to measure that branch, and deploy.js needs a bearer token,
// because a deploy is what an agent does.
//
// Addressing is the one thing here that is not obvious. Every request is dialled at BASE, the
// control plane's address, and a request meant for a site carries the site's own name in the Host
// header instead of in the URL. Site names cannot be resolved from inside a container at all: they
// are *.localhost, which is a rule browsers apply and no system resolver implements, and the
// scenarios build them from a timestamp, so no hosts entry could name them even if a resolver did
// play along. The server classifies a request by its Host header, port stripped
// (internal/server.Classify), so an address plus a Host header is the same request a browser makes.
// scripts/smoke.sh does exactly this with curl --resolve.

import http from 'k6/http'
import { check } from 'k6'

// The stack's host ports are overridable, because 8080 and 9090 are taken on some machines, so
// make load passes both of these from the same variables the compose targets use. The defaults are
// the spec 13.3 values the stack itself defaults to, and they are the only place a port is spelled:
// every host name below is built from BASE.
export const BASE = (__ENV.BASE_URL || 'http://drop.localhost:8080').replace(/\/+$/, '')
export const METRICS = __ENV.METRICS_URL || 'http://drop.localhost:9090/metrics'

// CONTROL_HOST is BASE's host with its port, which is the suffix every site name is built on.
export const CONTROL_HOST = BASE.replace(/^https?:\/\//, '')

// Plan 2's cookie names carry the __Host- and __Secure- prefixes over https and drop them over plain
// http, so the names follow BASE's scheme rather than being spelled for the development stack.
const secure = BASE.startsWith('https://')
export const SESSION_COOKIE = secure ? '__Host-dropshelf_session' : 'dropshelf_session'
export const VISITOR_COOKIE = secure ? '__Secure-dropshelf_visitor' : 'dropshelf_visitor'

/** siteHost is the name a site with this slug serves under, port included, as a browser would send it. */
export function siteHost(slug) {
  return `${slug}.${CONTROL_HOST}`
}

/**
 * loginThroughDex performs the browser's redirect chain with k6's cookie jar: /auth/login, Dex's
 * form, back to /auth/callback. Returns the two cookie values. k6 follows redirects by default and
 * its jar keeps cookies per host, so the visitor cookie for the control plane is what site hosts
 * need. The chain leaves the control plane for Dex's issuer host, which is why make load maps that
 * name in the container's hosts file as well.
 */
export function loginThroughDex(email, password) {
  const jar = http.cookieJar()
  const start = http.get(`${BASE}/auth/login`, { tags: { name: 'GET /auth/login' } })
  check(start, { 'dex form reached': (r) => r.status === 200 && r.url.includes('/dex/auth') })
  const form = start.submitForm({ fields: { login: email, password }, params: { tags: { name: 'POST dex login' } } })
  check(form, { 'logged in': (r) => r.status === 200 && r.url.startsWith(BASE) })
  const cookies = jar.cookiesForURL(`${BASE}/`)
  const session = cookies[SESSION_COOKIE] && cookies[SESSION_COOKIE][0]
  const visitor = cookies[VISITOR_COOKIE] && cookies[VISITOR_COOKIE][0]
  if (!session || !visitor) {
    throw new Error(`login as ${email} did not set both cookies; the jar holds ${Object.keys(cookies).join(', ') || 'nothing'}`)
  }
  return { session, visitor }
}

export function createToken(session, name) {
  const res = http.post(`${BASE}/api/v1/tokens`, JSON.stringify({ name, expiresIn: '1d' }), {
    headers: { 'Content-Type': 'application/json', Origin: BASE, Cookie: `${SESSION_COOKIE}=${session}` },
    tags: { name: 'POST /api/v1/tokens' },
  })
  check(res, { 'token created': (r) => r.status === 201 })
  if (res.status !== 201) throw new Error(`token ${name} was refused: ${res.status} ${body(res)}`)
  return res.json('token')
}

// Every request below names its own metric tag. Without one k6 tags a request with its URL, and
// these URLs carry a timestamped slug, a deploy id or an iteration counter, so a run would otherwise
// accumulate one metric tag per request.

export function deployZip(token, slug, zipBytes, retention) {
  const q = slug ? `?slug=${slug}&retention=${retention}` : `?retention=${retention}`
  const res = http.post(`${BASE}/api/v1/sites${q}`, zipBytes, {
    headers: { 'Content-Type': 'application/zip', Authorization: `Bearer ${token}` },
    timeout: '120s',
    tags: { name: 'POST /api/v1/sites' },
  })
  check(res, { 'deploy accepted': (r) => r.status === 202 })
  if (res.status !== 202) throw new Error(`deploy of ${slug} was refused: ${res.status} ${body(res)}`)
  return res.json()
}

/**
 * waitLive long-polls one deploy until it leaves pending, and returns its terminal status, or
 * 'timeout' when maxSeconds ran out. A poll that does not answer 200 is thrown rather than retried:
 * a deploy whose status cannot be read is a broken run, not a slow one, and the message says which
 * status the server sent.
 */
export function waitLive(token, deployID, maxSeconds) {
  const deadline = Date.now() + maxSeconds * 1000
  while (Date.now() < deadline) {
    const res = http.get(`${BASE}/api/v1/deploys/${deployID}?wait=30s`, {
      headers: { Authorization: `Bearer ${token}` },
      timeout: '60s',
      tags: { name: 'GET /api/v1/deploys/:id' },
    })
    if (res.status !== 200) throw new Error(`polling deploy ${deployID}: ${res.status} ${body(res)}`)
    const status = res.json('status')
    if (status !== 'pending') return status
  }
  return 'timeout'
}

export function deleteSite(token, slug) {
  // A bodyless unsafe request sends no Content-Type: the server's CSRF middleware checks that header
  // for POST, PUT and PATCH only, and RFC 9110 ties it to content.
  return http.del(`${BASE}/api/v1/sites/${slug}`, null, {
    headers: { Authorization: `Bearer ${token}` },
    tags: { name: 'DELETE /api/v1/sites/:slug' },
  })
}

/**
 * siteGet asks a site host for a path with a visitor cookie. host is the site's own name and travels
 * in the Host header; the request itself is dialled at BASE. name is the metric tag, so that a
 * scenario walking 2,000 paths still reports as one.
 */
export function siteGet(host, path, visitor, name) {
  return http.get(`${BASE}${path}`, {
    headers: { Host: host, Cookie: `${VISITOR_COOKIE}=${visitor}` },
    tags: { name: name || path },
  })
}

/**
 * blobOpsTotal sums dropshelf_blob_ops_total over its op label (the name Plan 1 registered in
 * internal/obs/metrics.go). The labels are not read, so an op added later is counted without this
 * having to know its name.
 */
export function blobOpsTotal() {
  const res = http.get(METRICS, { tags: { name: 'GET /metrics' } })
  if (res.status !== 200) throw new Error(`${METRICS} answered ${res.status}`)
  let sum = 0
  for (const line of String(res.body).split('\n')) {
    if (line.startsWith('dropshelf_blob_ops_total')) sum += Number(line.split(' ').pop())
  }
  return sum
}

/** body is the first part of a response body, for a failure message. */
function body(res) {
  return String(res.body).slice(0, 300)
}
