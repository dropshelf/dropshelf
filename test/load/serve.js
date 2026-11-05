// The serving half of spec 15's acceptance gate: cached hits, cold misses and 404s on a known drop,
// with the thresholds declared here so a regression fails the run.
//
// The scenarios run one after another rather than together, so each measures only its own traffic.
// The 404 scenario goes first, right after setup reads the blob counter, and a one-iteration
// scenario reads the counter again when the 404s are over: the difference is what the 404s cost the
// bucket, and spec 15 says it must be zero. The cold-miss window is bracketed the same way, by one
// iteration that reads the object cache's counters on either side of it, because a percentile over
// requests the server answered from the disk object cache would not be a cold-miss number at all.
//
// Run it through make load, which needs the dex stack up (make compose-dex): the gate measures the
// auth branch, so every drop request carries a visitor cookie obtained once at the start of the run.

import { check, sleep } from 'k6'
import exec from 'k6/execution'
import http from 'k6/http'
import { Counter, Trend } from 'k6/metrics'
import { blobOpsTotal, createToken, deleteDrop, deployZip, hardFail, loginThroughDex, metricSum, metricsSnapshot, dropGet, dropHost, waitLive } from './lib.js'

// The cached-hit scenario has two profiles, chosen with LOAD_PROFILE (make load LOAD_PROFILE=...).
//
// spec, the default, is spec 15's own numbers, for a machine where the stack has its vCPU to itself
// and k6 runs beside it on cores of its own: 5,000 a second, p50 under 2 ms, p99 under 10 ms. A
// laptop meets it by a wide margin (measured 2026-10-25: p50 0.40 ms, p99 1.12 ms, 300,003
// delivered, none dropped).
//
// runner is the nightly's, on GitHub's hosted runner, which has two CPUs: the stack's one and one
// that k6, Postgres, MinIO, Dex and Docker share. There the stack serves 404s and cold misses as fast
// as a laptop (p99 1.1 ms and 3 to 4.5 ms over a month of nightlies), but the whole machine tops out
// near 3,400 requests a second, so spec 15's rate only ever measured k6 and the server queueing
// behind each other: p50 around 80 ms and a third of the arrivals dropped, every night since the
// first. This profile holds a rate under half that ceiling, with limits loose enough for a shared
// machine and still an order of magnitude under what a slowdown in the serving path would show. It
// guards against regressions; it does not certify spec 15, which make load on a real machine does.
const PROFILES = {
  spec: { cachedHitRate: 5000, cachedHitP50: 2, cachedHitP99: 10 },
  runner: { cachedHitRate: 1500, cachedHitP50: 3, cachedHitP99: 25 },
}
const PROFILE_NAME = __ENV.LOAD_PROFILE || 'spec'
const PROFILE = PROFILES[PROFILE_NAME]
if (!PROFILE) throw new Error(`LOAD_PROFILE ${PROFILE_NAME} is not one of ${Object.keys(PROFILES).join(', ')}`)

// The 404 scenario's answers are the point of it, so they are not failed requests: without this,
// http_req_failed reported its 15,001 requests as a failure rate in every summary. A 404 anywhere
// else is still caught, by the checks each scenario makes on its status.
http.setResponseCallback(http.expectedStatuses({ min: 200, max: 399 }, 404))

// Every number a scenario and its thresholds share is declared once here, so that the traffic and
// the assertion made about it cannot drift apart.
//
// The cached-hit arrival rate, and the window it is held for.
const CACHED_HIT_RATE = PROFILE.cachedHitRate
const CACHED_HIT_SECONDS = 60
const CACHED_HIT_ARRIVALS = CACHED_HIT_RATE * CACHED_HIT_SECONDS
// The fixture and the cold-miss scenario are sized together, and the path index below is derived
// from the same numbers. Every cold-miss request takes an object that no request has touched yet,
// so the fixture has to hold more objects than the scenario makes requests: 1,500 arrivals against
// 2,000 objects.
const COLD_MISS_OBJECTS = 2000
const COLD_MISS_RATE = 50
const COLD_MISS_SECONDS = 30
const COLD_MISS_ARRIVALS = COLD_MISS_RATE * COLD_MISS_SECONDS
// The cold-miss window on the run's clock, and the reading that brackets it: it starts in the gap
// after the cached-hit scenario and waits until two seconds past the end of the window.
const COLD_MISS_AT = 100
const CACHE_READ_AT = 97
const CACHE_READ_WAIT = COLD_MISS_AT + COLD_MISS_SECONDS + 2 - CACHE_READ_AT

export const options = {
  // setup logs in, mints a token and deploys the fixture, which is more than the 60 second default.
  setupTimeout: '300s',
  scenarios: {
    not_found: {
      executor: 'constant-arrival-rate', exec: 'notFound', rate: 500, timeUnit: '1s', duration: '30s',
      preAllocatedVUs: 50, maxVUs: 200, startTime: '0s',
    },
    count_after_404: {
      executor: 'shared-iterations', exec: 'countAfter404', vus: 1, iterations: 1, startTime: '32s',
    },
    cached_hit: {
      executor: 'constant-arrival-rate', exec: 'cachedHit', rate: CACHED_HIT_RATE, timeUnit: '1s',
      duration: `${CACHED_HIT_SECONDS}s`, preAllocatedVUs: 200, maxVUs: 600, startTime: '35s',
    },
    // One iteration brackets the cold-miss window: it takes the object cache's counters in the gap
    // before the window and again in the gap after it, so what it reports belongs to the cold-miss
    // scenario and nothing else. Two scenarios could not do this, because a k6 VU shares no state
    // with another, so the pair of readings has to be one iteration that waits through the window.
    cold_miss_cache: {
      executor: 'shared-iterations', exec: 'coldMissCache', vus: 1, iterations: 1,
      startTime: `${CACHE_READ_AT}s`, maxDuration: `${CACHE_READ_WAIT + 30}s`,
    },
    cold_miss: {
      executor: 'constant-arrival-rate', exec: 'coldMiss', rate: COLD_MISS_RATE, timeUnit: '1s',
      duration: `${COLD_MISS_SECONDS}s`, preAllocatedVUs: 20, maxVUs: 100, startTime: `${COLD_MISS_AT}s`,
    },
  },
  thresholds: {
    // Spec 15: a cached small hit is p50 under 2 ms and p99 under 10 ms at 5,000 requests per second
    // or more. The rate is asserted as a count, 5,000 per second for the scenario's 60 seconds,
    // because k6 divides a metric's rate by the length of the whole run rather than by the window
    // the tag selects: 300,000 requests delivered inside a 60 second scenario of a 160 second run
    // are reported as 1,875 per second, so a rate threshold would fail on arithmetic whatever the
    // server did.
    //
    // The count carries a slack of ten arrivals, and the assertion that no arrival was dropped is
    // made directly instead. k6's arrival scheduler does not deliver exactly the product at the
    // window's edge: three consecutive runs of this script against this stack delivered 300,001,
    // 300,001 and 299,999, with no dropped iterations in any of them and p50 within half a
    // microsecond each time, so `count>=300000` failed the run that was in fact the fastest of the
    // three. That is an artefact of the boundary and it is O(1); a server that cannot keep up loses
    // arrivals in a way k6 counts, as dropped iterations, which is what the second line asserts and
    // is where a real regression appears. Ten is five times the spread measured.
    'http_req_duration{scenario:cached_hit}': [`p(50)<${PROFILE.cachedHitP50}`, `p(99)<${PROFILE.cachedHitP99}`],
    'http_reqs{scenario:cached_hit}': [`count>=${CACHED_HIT_ARRIVALS - 10}`],
    'dropped_iterations{scenario:cached_hit}': ['count==0'],
    'http_req_duration{scenario:cold_miss}': ['p(99)<100'],
    'http_req_duration{scenario:not_found}': ['p(99)<5'],
    blob_ops_during_404: ['count==0'],
    // What makes the cold-miss percentile above mean what it says. Every path in that scenario is
    // an object nothing has touched, so the server's own object cache must report no hit at all
    // over the window, and one first touch for all but a handful of the 1,500 arrivals. Without
    // these two the percentile is unfalsifiable: the committed index sent about nine in ten of
    // those requests to an object already in the cache, and the run was green.
    cold_miss_cache_hits: ['count==0'],
    cold_miss_first_touches: [`count>=${Math.floor(COLD_MISS_ARRIVALS * 0.99)}`],
    // The three readings the two assertions above rest on: one after the 404 window and two around
    // the cold-miss window. A reading that cannot be taken throws, and a k6 exception inside a VU
    // iteration ends that iteration silently, which would leave both deltas with no samples and
    // both `count==0` thresholds green having observed nothing. A counter with no samples fails a
    // count threshold, so this is what turns a lost reading into a red run.
    metric_readings: ['count==3'],
    checks: ['rate>0.999'],
  },
}

const blobOpsDuring404 = new Counter('blob_ops_during_404')
const coldMissCacheHits = new Counter('cold_miss_cache_hits')
const coldMissFirstTouches = new Counter('cold_miss_first_touches')
const metricReadings = new Counter('metric_readings')
const coldMissMs = new Trend('cold_miss_ms', true)

/**
 * objectCache reads the server's object cache counters, and the bucket gets alongside them, from
 * one exposition body. A hit is a request the disk object cache answered (internal/diskcache,
 * through internal/serve.Handler's cachedFile), a miss is a first touch, and a first touch is what
 * spec 15 means by a cold miss: the bucket get that follows it is the latency being measured.
 */
function objectCache() {
  const body = metricsSnapshot()
  const reading = {
    hits: metricSum(body, 'dropshelf_cache_hits_total', { cache: 'object' }),
    misses: metricSum(body, 'dropshelf_cache_misses_total', { cache: 'object' }),
    gets: metricSum(body, 'dropshelf_blob_ops_total', { op: 'get' }),
  }
  metricReadings.add(1)
  return reading
}

export function setup() {
  const { visitor, session } = loginThroughDex('admin@example.com', 'password')
  const token = createToken(session, `k6-serve-${Date.now()}`)
  // The cold-miss scenario needs many distinct objects; a small fixture with 2,000 files is
  // generated inline so nothing on disk is required for this script.
  const files = { 'index.html': 'hello' }
  for (let i = 0; i < COLD_MISS_OBJECTS; i++) files[`f/${i}.txt`] = `file ${i} ` + 'x'.repeat(200)
  const zip = zipOf(files)
  const slug = `k6-serve-${Date.now()}`
  const accepted = deployZip(token, slug, zip, '1d')
  const status = waitLive(token, accepted.deploy.id, 120)
  if (status !== 'live') throw new Error(`fixture deploy ${status}`)
  const host = dropHost(slug)
  // One request before the counter is read, so that the 404 scenario measures 404s and nothing else.
  // A drop's first request loads its manifest from the bucket, once per deploy per replica
  // (internal/serve.ManifestCache), and reading the counter before that would put that one get
  // inside the 404 window and fail a threshold that is about the 404 path.
  const warm = dropGet(host, '/', visitor, '/')
  check(warm, { 'fixture serves': (r) => r.status === 200 })
  if (warm.status !== 200) throw new Error(`fixture drop ${host} answered ${warm.status}`)
  // A second request to the same path, which the object cache answers. Its only job is to bring
  // dropshelf_cache_hits_total{cache="object"} into existence before any reading looks for it: a
  // Prometheus counter's child is created on its first observation, and a reading that finds no
  // matching series fails the run rather than returning zero, which is the point of reading it
  // strictly. On this stack the two counters already exist; on a stack started a moment ago the
  // hits child would not, and the gate would go red for a reason that is not the server's.
  const warmAgain = dropGet(host, '/', visitor, '/')
  check(warmAgain, { 'fixture serves from cache': (r) => r.status === 200 })
  const before404 = blobOpsTotal()
  return { visitor, host, slug, token, before404 }
}

export function cachedHit(data) {
  check(dropGet(data.host, '/', data.visitor, '/'), { 'hit 200': (r) => r.status === 200 })
}

export function coldMiss(data) {
  // The index is unique across the whole scenario, and it has to be: this is the one scenario whose
  // number means nothing unless every request is a first touch.
  //
  // A per-VU index cannot do it. constant-arrival-rate hands each arrival to whichever VU is free,
  // so __ITER counts that VU's own iterations, nothing tells a VU how many it will run, and the
  // pool grows from preAllocatedVUs towards maxVUs on demand. A slice sized in advance is therefore
  // either too narrow, and a VU that runs more iterations than its slice holds walks back over
  // objects it has already fetched, or it is carved for VUs that never get allocated. The committed
  // expression was the sharp case of that: (__VU * 1000 + __ITER) % 2000 gives __VU * 1000 % 2000 as
  // 0 for every even VU and 1000 for every odd one, so the whole scenario walked two sequences of
  // paths and every VU of the same parity asked for the same object at the same iteration number.
  // Measured on this stack with that expression in place: 1,501 requests reached 151 distinct
  // objects, the server counted 151 first touches and 1,350 object cache hits over the window, and
  // every spec 15 threshold was green, so the percentile reported for cold misses was nine tenths
  // a measurement of cache hits.
  //
  // exec.scenario.iterationInTest is k6's own scenario-wide, zero-based iteration number, unique
  // for the whole scenario across every VU, which is exactly the index this needs. 1,500 arrivals
  // against 2,000 objects fit, so it never has to wrap, and the guard below says so out loud rather
  // than wrapping quietly onto an object that is already warm.
  const i = exec.scenario.iterationInTest
  if (i >= COLD_MISS_OBJECTS) {
    hardFail('cold-miss index inside the fixture',
      `cold-miss iteration ${i} has no untouched object left: the fixture holds ${COLD_MISS_OBJECTS}`)
  }
  const res = dropGet(data.host, `/f/${i}.txt`, data.visitor, '/f/:n.txt')
  coldMissMs.add(res.timings.duration)
  check(res, { 'miss 200': (r) => r.status === 200 })
}

/**
 * coldMissCache is one iteration that reads the object cache counters on either side of the
 * cold-miss window and records what the window cost, so the percentile above is falsifiable: a hit
 * inside that window means the disk object cache answered the request without going to the bucket.
 */
export function coldMissCache() {
  const before = objectCache()
  sleep(CACHE_READ_WAIT)
  const after = objectCache()
  const hits = after.hits - before.hits
  const misses = after.misses - before.misses
  console.log(`cold-miss window: ${misses} first touches, ${hits} object cache hits, ${after.gets - before.gets} bucket gets, over ${COLD_MISS_ARRIVALS} arrivals`)
  coldMissCacheHits.add(hits)
  coldMissFirstTouches.add(misses)
}

export function notFound(data) {
  const res = dropGet(data.host, `/missing/${__VU}-${__ITER}.html`, data.visitor, '/missing/:n.html')
  check(res, { '404': (r) => r.status === 404 })
}

// countAfter404 runs once, after the 404 scenario and before anything touches the bucket again. A
// 404 is answered from the manifest, so the counter must read exactly what setup saw. The delta is
// added even when it is zero, so the threshold judges a metric that has been observed, and the
// reading counts itself, so a reading that could not be taken at all takes the run down with it.
export function countAfter404(data) {
  const after = blobOpsTotal()
  const delta = after - data.before404
  console.log(`blob ops: ${data.before404} before the 404 scenario, ${after} after, delta ${delta}`)
  blobOpsDuring404.add(delta)
  metricReadings.add(1)
}

export function teardown(data) {
  deleteDrop(data.token, data.slug)
}

// zipOf writes a minimal stored zip (no compression) so the script has no dependency.
function zipOf(files) {
  const enc = (s) => new TextEncoder().encode(s)
  const parts = []
  const central = []
  let offset = 0
  const crcTable = new Uint32Array(256).map((_, n) => {
    let c = n
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
    return c >>> 0
  })
  const crc32 = (u8) => {
    let c = 0xffffffff
    for (const b of u8) c = crcTable[(c ^ b) & 0xff] ^ (c >>> 8)
    return (c ^ 0xffffffff) >>> 0
  }
  const u16 = (n) => [n & 0xff, (n >>> 8) & 0xff]
  const u32 = (n) => [n & 0xff, (n >>> 8) & 0xff, (n >>> 16) & 0xff, (n >>> 24) & 0xff]
  for (const [name, content] of Object.entries(files)) {
    const nameB = enc(name)
    const data = enc(content)
    const crc = crc32(data)
    const local = new Uint8Array([...u32(0x04034b50), ...u16(20), ...u16(0), ...u16(0), ...u16(0), ...u16(0), ...u32(crc), ...u32(data.length), ...u32(data.length), ...u16(nameB.length), ...u16(0), ...nameB])
    parts.push(local, data)
    central.push(new Uint8Array([...u32(0x02014b50), ...u16(20), ...u16(20), ...u16(0), ...u16(0), ...u16(0), ...u16(0), ...u32(crc), ...u32(data.length), ...u32(data.length), ...u16(nameB.length), ...u16(0), ...u16(0), ...u16(0), ...u16(0), ...u32(0), ...u32(offset), ...nameB]))
    offset += local.length + data.length
  }
  const centralSize = central.reduce((n, c) => n + c.length, 0)
  const end = new Uint8Array([...u32(0x06054b50), ...u16(0), ...u16(0), ...u16(central.length), ...u16(central.length), ...u32(centralSize), ...u32(offset), ...u16(0)])
  const total = offset + centralSize + end.length
  const out = new Uint8Array(total)
  let p = 0
  for (const c of [...parts, ...central, end]) {
    out.set(c, p)
    p += c.length
  }
  return out.buffer
}
