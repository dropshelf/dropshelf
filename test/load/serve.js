// The serving half of spec 15's acceptance gate: cached hits, cold misses and 404s on a known site,
// with the thresholds declared here so a regression fails the run.
//
// The scenarios run one after another rather than together, so each measures only its own traffic.
// The 404 scenario goes first, right after setup reads the blob counter, and a one-iteration
// scenario reads the counter again when the 404s are over: the difference is what the 404s cost the
// bucket, and spec 15 says it must be zero.
//
// Run it through make load, which needs the dex stack up (make compose-dex): the gate measures the
// auth branch, so every site request carries a visitor cookie obtained once at the start of the run.

import { check } from 'k6'
import { Counter, Trend } from 'k6/metrics'
import { blobOpsTotal, createToken, deleteSite, deployZip, loginThroughDex, siteGet, siteHost, waitLive } from './lib.js'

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
      executor: 'constant-arrival-rate', exec: 'cachedHit', rate: 5000, timeUnit: '1s', duration: '60s',
      preAllocatedVUs: 200, maxVUs: 600, startTime: '35s',
    },
    cold_miss: {
      executor: 'constant-arrival-rate', exec: 'coldMiss', rate: 50, timeUnit: '1s', duration: '30s',
      preAllocatedVUs: 20, maxVUs: 100, startTime: '100s',
    },
  },
  thresholds: {
    // Spec 15: a cached small hit is p50 under 2 ms and p99 under 10 ms at 5,000 requests per second
    // or more. The rate is asserted as a count, 5,000 per second for the scenario's 60 seconds,
    // because k6 divides a metric's rate by the length of the whole run rather than by the window
    // the tag selects: 300,000 requests delivered inside a 60 second scenario of a 160 second run
    // are reported as 1,875 per second, so a rate threshold would fail on arithmetic whatever the
    // server did. A count is independent of the run's length, and a constant-arrival-rate scenario
    // that cannot keep up drops the iterations it has no VU for, which lowers the count, so this
    // still fails on a server that slows down, and on arrivals that come late.
    'http_req_duration{scenario:cached_hit}': ['p(50)<2', 'p(99)<10'],
    'http_reqs{scenario:cached_hit}': ['count>=300000'],
    'http_req_duration{scenario:cold_miss}': ['p(99)<100'],
    'http_req_duration{scenario:not_found}': ['p(99)<5'],
    blob_ops_during_404: ['count==0'],
    checks: ['rate>0.999'],
  },
}

const blobOpsDuring404 = new Counter('blob_ops_during_404')
const coldMissMs = new Trend('cold_miss_ms', true)

export function setup() {
  const { visitor, session } = loginThroughDex('admin@example.com', 'password')
  const token = createToken(session, `k6-serve-${Date.now()}`)
  // The cold-miss scenario needs many distinct objects; a small fixture with 2,000 files is
  // generated inline so nothing on disk is required for this script.
  const files = { 'index.html': 'hello' }
  for (let i = 0; i < 2000; i++) files[`f/${i}.txt`] = `file ${i} ` + 'x'.repeat(200)
  const zip = zipOf(files)
  const slug = `k6-serve-${Date.now()}`
  const accepted = deployZip(token, slug, zip, '1d')
  const status = waitLive(token, accepted.deploy.id, 120)
  if (status !== 'live') throw new Error(`fixture deploy ${status}`)
  const host = siteHost(slug)
  // One request before the counter is read, so that the 404 scenario measures 404s and nothing else.
  // A site's first request loads its manifest from the bucket, once per deploy per replica
  // (internal/serve.ManifestCache), and reading the counter before that would put that one get
  // inside the 404 window and fail a threshold that is about the 404 path.
  const warm = siteGet(host, '/', visitor, '/')
  check(warm, { 'fixture serves': (r) => r.status === 200 })
  if (warm.status !== 200) throw new Error(`fixture site ${host} answered ${warm.status}`)
  const before404 = blobOpsTotal()
  return { visitor, host, slug, token, before404 }
}

export function cachedHit(data) {
  check(siteGet(data.host, '/', data.visitor, '/'), { 'hit 200': (r) => r.status === 200 })
}

export function coldMiss(data) {
  // Each VU walks its own slice of the 2,000 files once, so most requests are first touches.
  const i = (__VU * 1000 + __ITER) % 2000
  const res = siteGet(data.host, `/f/${i}.txt`, data.visitor, '/f/:n.txt')
  coldMissMs.add(res.timings.duration)
  check(res, { 'miss 200': (r) => r.status === 200 })
}

export function notFound(data) {
  const res = siteGet(data.host, `/missing/${__VU}-${__ITER}.html`, data.visitor, '/missing/:n.html')
  check(res, { '404': (r) => r.status === 404 })
}

// countAfter404 runs once, after the 404 scenario and before anything touches the bucket again. A
// 404 is answered from the manifest, so the counter must read exactly what setup saw. The delta is
// added even when it is zero, so the threshold judges a metric that has been observed.
export function countAfter404(data) {
  const after = blobOpsTotal()
  const delta = after - data.before404
  console.log(`blob ops: ${data.before404} before the 404 scenario, ${after} after, delta ${delta}`)
  blobOpsDuring404.add(delta)
}

export function teardown(data) {
  deleteSite(data.token, data.slug)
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
