// Shared login, deploy and metric helpers for spec 15's acceptance gate. Both scripts obtain their
// credentials once in setup(): serve.js needs the visitor cookie, because a drop host is behind the
// auth branch and the gate is meant to measure that branch, and deploy.js needs a bearer token,
// because a deploy is what an agent does.
//
// Addressing is the one thing here that is not obvious. Every request is dialled at BASE, the
// control plane's address, and a request meant for a drop carries the drop's own name in the Host
// header instead of in the URL. Drop names cannot be resolved from inside a container at all: they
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

// CONTROL_HOST is BASE's host with its port, which is the suffix every drop name is built on.
export const CONTROL_HOST = BASE.replace(/^https?:\/\//, '')

// Plan 2's cookie names carry the __Host- and __Secure- prefixes over https and drop them over plain
// http, so the names follow BASE's scheme rather than being spelled for the development stack.
const secure = BASE.startsWith('https://')
export const SESSION_COOKIE = secure ? '__Host-dropshelf_session' : 'dropshelf_session'
export const VISITOR_COOKIE = secure ? '__Secure-dropshelf_visitor' : 'dropshelf_visitor'

/** dropHost is the name a drop with this slug serves under, port included, as a browser would send it. */
export function dropHost(slug) {
  return `${slug}.${CONTROL_HOST}`
}

/**
 * loginThroughDex performs the browser's redirect chain with k6's cookie jar: /auth/login, Dex's
 * form, back to /auth/callback. Returns the two cookie values. k6 follows redirects by default and
 * its jar keeps cookies per host, so the visitor cookie for the control plane is what drop hosts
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
  const q = slug ? `?type=site&slug=${slug}&retention=${retention}` : `?type=site&retention=${retention}`
  const res = http.post(`${BASE}/api/v1/drops${q}`, zipBytes, {
    headers: { 'Content-Type': 'application/zip', Authorization: `Bearer ${token}` },
    timeout: '120s',
    tags: { name: 'POST /api/v1/drops' },
  })
  check(res, { 'deploy accepted': (r) => r.status === 202 })
  if (res.status !== 202) throw new Error(`deploy of ${slug} was refused: ${res.status} ${body(res)}`)
  return res.json()
}

/**
 * hardFail records a failed check under name and then throws message.
 *
 * A bare throw is invisible to a k6 threshold. An exception inside a VU iteration ends that one
 * iteration and nothing else: the run carries on, no metric records that anything went wrong, and
 * the samples the rest of that iteration would have taken are never taken. Measured on the committed
 * code: deploy.js with three iterations, one of which throws the way a failed status poll throws,
 * exits 0 with `checks: rate==1` and `deploy_live_seconds: p(95)<15` both green, having measured two
 * deploys and called it three. A failed check first means the checks threshold sees it, so a run that
 * lost an iteration cannot come back green. Where a lost iteration would also lose a reading that no
 * check covers, the scenario counts its readings and thresholds the count as well.
 *
 * So what has to come through here is a throw that can happen inside an iteration with no check
 * beside it. Three bare throws remain above and none of them is that. createToken and deployZip
 * record a failed check on the same response immediately before throwing, which is the half that
 * matters, since the checks threshold sees the failure whether or not the throw itself is visible.
 * loginThroughDex's missing-cookie throw records no check of its own and needs none: it is reached
 * only from setup(), where an exception aborts the whole run rather than quietly costing it one
 * iteration.
 */
export function hardFail(name, message) {
  // The predicate object is built rather than written with a computed key, so this stays inside the
  // ES5 surface k6's runtime is certain to accept for a check's condition map.
  const failed = {}
  failed[name] = () => false
  check(null, failed)
  throw new Error(message)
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
    if (res.status !== 200) {
      hardFail('deploy poll answered 200', `polling deploy ${deployID}: ${res.status} ${body(res)}`)
    }
    const status = res.json('status')
    if (status !== 'pending') return status
  }
  return 'timeout'
}

export function deleteDrop(token, slug) {
  // A bodyless unsafe request sends no Content-Type: the server's CSRF middleware checks that header
  // for POST, PUT and PATCH only, and RFC 9110 ties it to content.
  return http.del(`${BASE}/api/v1/drops/${slug}`, null, {
    headers: { Authorization: `Bearer ${token}` },
    tags: { name: 'DELETE /api/v1/drops/:slug' },
  })
}

/**
 * dropGet asks a drop host for a path with a visitor cookie. host is the drop's own name and travels
 * in the Host header; the request itself is dialled at BASE. name is the metric tag, so that a
 * scenario walking 2,000 paths still reports as one.
 */
export function dropGet(host, path, visitor, name) {
  return http.get(`${BASE}${path}`, {
    headers: { Host: host, Cookie: `${VISITOR_COOKIE}=${visitor}` },
    tags: { name: name || path },
  })
}

/**
 * metricsSnapshot reads the exposition text once. One body serves every metric a reading needs, so
 * counters compared against each other are read at the same instant rather than a request apart.
 */
export function metricsSnapshot() {
  const res = http.get(METRICS, { tags: { name: 'GET /metrics' } })
  if (res.status !== 200) hardFail('metrics endpoint answered 200', `${METRICS} answered ${res.status}`)
  return String(res.body)
}

/**
 * metricSum sums one counter in an exposition body over the series carrying every label in labels
 * (omit labels for all of them), and fails the run when the reading cannot be taken.
 *
 * The strictness is the point. A sum that starts at zero and is returned as zero when nothing
 * matched reads exactly like a real zero, so a metric that has been renamed, relabelled or removed
 * would leave both snapshots at zero and every delta assertion in this gate passing having observed
 * nothing at all. That is the worst way for a performance gate to fail, because the run is green:
 * measured on the committed parse against this stack, the real name summed to 16,490 and
 * dropshelf_blob_ops_renamed_total summed to 0, and `blob_ops_during_404: count==0` passed on the
 * second reading. So: at least one matching series, a finite value from every one of them, and a
 * name that ends where the metric's name ends, since a prefix match would also take
 * dropshelf_blob_ops_total_renamed and a histogram's _sum and _bucket companions.
 */
export function metricSum(body, name, labels) {
  const want = labels || {}
  let sum = 0
  let series = 0
  for (const line of body.split('\n')) {
    if (line.charAt(0) === '#') continue // a HELP or TYPE comment carries the name but no sample
    const value = seriesValue(line, name, want)
    if (value === null) continue // a different metric, or a series without every wanted label
    if (!Number.isFinite(value)) {
      hardFail(`${name} reads as a number`, `${name} has a sample that is not finite: ${line}`)
    }
    sum += value
    series++
  }
  if (series === 0) {
    hardFail(`${name} was found in ${METRICS}`,
      `no series matched ${name}${labelText(want)} in ${METRICS}: this gate cannot assert anything about a metric it did not read`)
  }
  return sum
}

/**
 * seriesValue returns one exposition line's value when the line is a sample of name carrying every
 * label in want, null when the line is some other series, and NaN when it matched but holds no
 * readable value. NaN rather than 0 matters: Number('') is 0, so an empty value would otherwise be
 * summed as a real zero.
 */
function seriesValue(line, name, want) {
  if (!line.startsWith(name)) return null
  const rest = line.slice(name.length)
  let labelPart = ''
  let valuePart = ''
  if (rest.charAt(0) === '{') {
    const close = rest.indexOf('}')
    if (close < 0) return null
    labelPart = rest.slice(1, close)
    valuePart = rest.slice(close + 1)
  } else if (rest.charAt(0) === ' ') {
    valuePart = rest
  } else {
    return null // the name continues, so this is a different metric
  }
  for (const key of Object.keys(want)) {
    if (labelPart.indexOf(`${key}="${want[key]}"`) < 0) return null
  }
  // A sample may carry a timestamp after the value, which is not part of it.
  const fields = valuePart.trim().split(/\s+/)
  if (fields[0] === '') return NaN
  return Number(fields[0])
}

/** labelText renders a label set for a failure message. */
function labelText(labels) {
  const keys = Object.keys(labels)
  if (keys.length === 0) return ''
  return `{${keys.map((k) => `${k}="${labels[k]}"`).join(',')}}`
}

/**
 * blobOpsTotal sums dropshelf_blob_ops_total over its op label (the name Plan 1 registered in
 * internal/obs/metrics.go). The labels are not read, so an op added later is counted without this
 * having to know its name.
 */
export function blobOpsTotal() {
  return metricSum(metricsSnapshot(), 'dropshelf_blob_ops_total')
}

/** body is the first part of a response body, for a failure message. */
function body(res) {
  return String(res.body).slice(0, 300)
}
