// The data-path load run: five kinds of user, at the same time, on the paths that reach Postgres.
//
// serve.js measures static serving one scenario after another, as the admin who owns the drop. That
// request touches the database next to never: the drop's row is cached for five seconds and the
// member's for thirty. This script asks for what does reach it on every request: a restricted drop
// viewed by someone who was added to it, whose every file is a grant lookup; token requests, each a
// token lookup; document writes, each a transaction; and the dashboard's listings. It asserts
// nothing about speed. It is there to be read beside what loadkit capture records while it runs.
//
// It needs a seeded load stack, which make load-data provides: seed.json names the members, each
// with a token and the two cookies a browser holds, and the drops worth asking for.
//
// A persona is one kind of user, and one arrival is one visit by one such user: a few requests in
// the order a browser or an agent makes them. The mix below is arrivals a second at LOAD_SCALE 1,
// and it is a first guess, not a measurement of any instance: change it here when real traffic says
// otherwise. LOAD_SCALE multiplies every rate, so the same mix can be run at twice or four times
// the size, and LOAD_MINUTES is how long every persona runs.

import { check } from 'k6'
import exec from 'k6/execution'
import http from 'k6/http'
import { BASE, SESSION_COOKIE, VISITOR_COOKIE, dropHost } from './lib.js'

const seed = JSON.parse(open('./seed.json'))
const SCALE = Number(__ENV.LOAD_SCALE || 1)
const MINUTES = Number(__ENV.LOAD_MINUTES || 5)
const RUN = __ENV.LOAD_RUN || 'manual'
if (!(SCALE > 0) || !(MINUTES > 0)) throw new Error('LOAD_SCALE and LOAD_MINUTES must be positive numbers')

const MIX = {
  public_viewer: 20,
  restricted_viewer: 10,
  data_user: 10,
  dashboard_user: 5,
  agent: 5,
}

// A 404 is an answer some visits expect, a 429 is the write limit doing its job, and neither is a
// failed request. A check on each call still says which status was wanted.
http.setResponseCallback(http.expectedStatuses({ min: 200, max: 399 }, 404, 429))

function rateOf(name) {
  return Math.max(1, Math.round(MIX[name] * SCALE))
}

function persona(name) {
  const rate = rateOf(name)
  return {
    executor: 'constant-arrival-rate', exec: name, rate, timeUnit: '1s', duration: `${MINUTES}m`,
    // A visit is several requests and a slow server makes each longer, so the pool is sized for a
    // visit that takes two seconds. Past that the arrivals are dropped, and k6 counts them.
    preAllocatedVUs: Math.min(rate * 2, 400), maxVUs: Math.max(rate * 2, 400),
  }
}

// Every request a persona makes, by the name it is tagged with. k6 reports a tagged series in its
// summary only when a threshold names it, so each gets one that cannot fail: the run reports these,
// it does not judge them.
const REQUESTS = {
  public_viewer: ['public page', 'public file', 'public comments'],
  restricted_viewer: ['restricted page', 'restricted file', 'restricted comments'],
  data_user: ['data list', 'data create', 'data patch'],
  dashboard_user: ['me', 'my drops', 'all drops', 'search drops', 'notifications', 'comments', 'add comment', 'admin drops', 'admin users'],
  agent: ['agent me', 'agent drops', 'agent drop', 'agent comments'],
}
const REPORTED = {}
for (const name of Object.keys(MIX)) {
  for (const request of REQUESTS[name]) REPORTED[`http_req_duration{name:${request}}`] = ['max>=0']
  REPORTED[`iteration_duration{scenario:${name}}`] = ['max>=0']
  REPORTED[`dropped_iterations{scenario:${name}}`] = ['count>=0']
}

export const options = {
  scenarios: Object.fromEntries(Object.keys(MIX).map((name) => [name, persona(name)])),
  thresholds: Object.assign({ checks: ['rate>0.99'] }, REPORTED),
  summaryTrendStats: ['avg', 'med', 'p(95)', 'p(99)', 'max', 'count'],
}

// Every member takes a turn: the scenario's own iteration number picks who is visiting, so no one
// member's cache entry or write limit carries the run.
function turn() {
  return exec.scenario.iterationInTest
}

function pick(list, i) {
  return list[i % list.length]
}

function asVisitor(member) {
  return { Cookie: `${VISITOR_COOKIE}=${member.visitor}` }
}

function asSession(member) {
  return { Cookie: `${SESSION_COOKIE}=${member.session}`, Origin: BASE }
}

function asAgent(member) {
  return { Authorization: `Bearer ${member.token}` }
}

/** get asks the control plane, or a drop when host is given, and checks the status. */
function get(name, path, headers, host, want) {
  const res = http.get(`${BASE}${path}`, { headers: host ? Object.assign({ Host: host }, headers) : headers, tags: { name } })
  const ok = {}
  ok[`${name} is ${want || 200}`] = (r) => r.status === (want || 200)
  check(res, ok)
  return res
}

function send(method, name, path, body, headers, host, wanted) {
  const all = Object.assign({ 'Content-Type': 'application/json' }, headers, host ? { Host: host } : {})
  const res = http.request(method, `${BASE}${path}`, JSON.stringify(body), { headers: all, tags: { name } })
  const ok = {}
  ok[`${name} is ${wanted.join(' or ')}`] = (r) => wanted.indexOf(r.status) >= 0
  check(res, ok)
  return res
}

// openDrop is what a browser does when a member follows a link to a drop: the page, the files the
// page names, then the comments, which the viewer's toolbar loads from the control plane.
function openDrop(kind, slug, member) {
  const host = dropHost(slug)
  get(`${kind} page`, '/', asVisitor(member), host)
  for (const file of seed.files) get(`${kind} file`, file, asVisitor(member), host)
  get(`${kind} comments`, `/api/v1/drops/${slug}/comments`, asSession(member))
}

export function public_viewer() {
  const i = turn()
  openDrop('public', pick(seed.public, i), pick(seed.members, i))
}

// The member is one who was added to the drop and neither owns it nor is an admin, so every one of
// these requests is decided by a grant read from the database.
export function restricted_viewer() {
  const i = turn()
  const drop = pick(seed.restricted, i)
  openDrop('restricted', drop.slug, seed.members[pick(drop.viewers, Math.floor(i / seed.restricted.length))])
}

// A member using a drop that keeps data, a tracker or a form: read the list, then change something.
// Half the visits add a document. The other half are a member coming back to edit one they added,
// since only its creator, the drop's owner, an editor or an admin may change a document. Each
// virtual user remembers what its visitors added, and until it has something to go back to, an
// edit visit adds a document instead.
const added = []
const REMEMBERED = 50

export function data_user() {
  const i = turn()
  const back = i % 2 === 1 && added.length > 0 ? added[i % added.length] : null
  const drop = back ? back.drop : pick(seed.data, i)
  const member = back ? back.member : pick(seed.members, i)
  const host = dropHost(drop.slug)
  const path = `/_dropshelf/db/${drop.collection}`
  const headers = Object.assign({ Origin: `http://${host}` }, asVisitor(member))
  get('data list', `${path}?limit=50`, asVisitor(member), host)
  if (back) {
    send('PATCH', 'data patch', `${path}/${back.id}`, { done: i % 4 === 1, touched: i }, headers, host, [200, 429])
    return
  }
  const res = send('POST', 'data create', path, { title: `Run ${RUN} item ${i}`, n: i, done: false }, headers, host, [201, 429])
  if (res.status === 201) {
    added.push({ drop, member, id: res.json('id') })
    if (added.length > REMEMBERED) added.shift()
  }
}

// A member on the dashboard: who am I, my drops, everything I may see, a search, what is new for
// me, and one drop's comments. One visit in ten leaves a comment, and one in twenty is the admin
// reading the admin lists.
export function dashboard_user() {
  const i = turn()
  if (i % 20 === 19) {
    get('admin drops', '/api/v1/admin/drops', asSession(seed.admin))
    get('admin users', '/api/v1/admin/users', asSession(seed.admin))
    return
  }
  const member = pick(seed.members, i)
  const headers = asSession(member)
  get('me', '/api/v1/me', headers)
  get('my drops', '/api/v1/drops', headers)
  get('all drops', '/api/v1/drops?all=true', headers)
  get('search drops', `/api/v1/drops?all=true&q=filler+${i % 1000}`, headers)
  get('notifications', '/api/v1/me/notifications', headers)
  // The seeder commented on every tenth filler drop, starting with the first, and those are public:
  // the restricted ones are the fifth of every five, which a multiple of ten never is.
  const slug = seed.filler[(i * 10) % seed.filler.length]
  get('comments', `/api/v1/drops/${slug}/comments`, headers)
  if (i % 10 === 0) {
    send('POST', 'add comment', `/api/v1/drops/${slug}/comments`, { body: `Run ${RUN}, visit ${i}.` }, headers, null, [201])
  }
}

// An agent or the CLI: every request carries a token, and every token is looked up.
export function agent() {
  const i = turn()
  const member = pick(seed.members, i)
  const headers = asAgent(member)
  get('agent me', '/api/v1/me', headers)
  get('agent drops', '/api/v1/drops', headers)
  const slug = pick(seed.public, i)
  get('agent drop', `/api/v1/drops/${slug}`, headers)
  get('agent comments', `/api/v1/drops/${slug}/comments`, headers)
}

// The summary goes to the run's folder as JSON, for loadkit summary, and to the terminal as text.
// A run started by hand, with no LOAD_RUN, writes to results/manual.
export function handleSummary(data) {
  const out = {}
  const personas = Object.keys(MIX).map((name) => ({ name, rate: rateOf(name), requests: REQUESTS[name] }))
  out[`results/${RUN}/k6.json`] = JSON.stringify({ scale: SCALE, minutes: MINUTES, personas, metrics: data.metrics }, null, 2)
  out.stdout = textSummary(data)
  return out
}

function textSummary(data) {
  const lines = [`data-path run ${RUN}: scale ${SCALE}, ${MINUTES} min`, '']
  const names = Object.keys(data.metrics).filter((k) => k.startsWith('http_req_duration{name:')).sort()
  lines.push('request'.padEnd(24) + 'count'.padStart(9) + 'med ms'.padStart(10) + 'p95 ms'.padStart(10) + 'p99 ms'.padStart(10) + 'max ms'.padStart(10))
  for (const key of names) {
    const v = data.metrics[key].values
    const name = key.slice('http_req_duration{name:'.length, -1)
    lines.push(name.padEnd(24) + String(v.count).padStart(9) + v.med.toFixed(1).padStart(10) + v['p(95)'].toFixed(1).padStart(10) +
      v['p(99)'].toFixed(1).padStart(10) + v.max.toFixed(1).padStart(10))
  }
  const checks = data.metrics.checks ? data.metrics.checks.values : { rate: 0, fails: 0 }
  const dropped = data.metrics.dropped_iterations ? data.metrics.dropped_iterations.values.count : 0
  lines.push('', `checks passed: ${(checks.rate * 100).toFixed(2)}% (${checks.fails} failed), arrivals dropped: ${dropped}`)
  for (const c of (data.root_group && data.root_group.checks) || []) {
    if (c.fails > 0) lines.push(`  failed ${c.fails} of ${c.fails + c.passes}: ${c.name}`)
  }
  lines.push('')
  return lines.join('\n')
}
