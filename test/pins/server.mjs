// The pin script's test harness. Three origins on three ports: the stand-in dashboard at
// http://localhost:7111 (and again at http://localhost:7114, a development dashboard on another port), the drop host at http://127.0.0.1:7112, and a stranger at
// http://127.0.0.1:7113 whose page a drop can frame. The drop host adds the real pin script to HTML
// only when the request says it is framed (Sec-Fetch-Dest: iframe), right after <head>, the way
// internal/serve does, and limits framing to the dashboard. A page opened as a document gets the
// comments widget and the pin engine in direct mode, with the comments routes answered from memory in
// the shape of the API's (reset and seed them at /__test). /?v=2 serves a page's .v2.html copy,
// which stands in for a deploy.
import { createServer } from 'node:http'
import { readFileSync, existsSync } from 'node:fs'
import { join, extname } from 'node:path'

const here = new URL('.', import.meta.url).pathname
const script = join(here, '../../internal/serve/pins_assets/pins.js')
const widget = join(here, '../../internal/serve/comments_assets/comments.js')
const DASH = 'http://localhost:7111'
const types = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8' }

const read = (root, path) => {
  const p = join(here, root, path)
  return existsSync(p) ? readFileSync(p) : null
}

const dashboard = (req, res) => {
  const url = new URL(req.url, 'http://x')
  const body = read('dash', url.pathname === '/' ? 'index.html' : url.pathname)
  if (!body) return res.writeHead(404).end()
  res.writeHead(200, { 'Content-Type': types[extname(url.pathname)] ?? types['.html'] }).end(body)
}
createServer(dashboard).listen(7111)
createServer(dashboard).listen(7114)

const ME = { id: 'u1', name: 'Ada', email: 'ada@example.com', canEdit: true, admin: false }
const ANCHOR_KEYS = ['path', 'selector', 'tag', 'text', 'box', 'width', 'point']
const stores = new Map()
const fresh = () => ({ threads: [], posted: [], listed: [], seq: 0 })
const storeOf = (req) => {
  const sid = /(?:^|; )sid=([^;]+)/.exec(req.headers.cookie ?? '')?.[1] ?? 'default'
  if (!stores.has(sid)) stores.set(sid, fresh())
  return stores.get(sid)
}
const json = (res, status, body) => res.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' }).end(body === undefined ? undefined : JSON.stringify(body))
const readBody = (req) => new Promise((ok) => {
  const chunks = []
  req.on('data', (c) => chunks.push(c))
  req.on('end', () => {
    try {
      ok(JSON.parse(Buffer.concat(chunks).toString('utf8') || 'null'))
    } catch {
      ok(undefined)
    }
  })
})
const thread = (t) => ({
  id: t.id, number: t.number, author: { id: ME.id, name: ME.name, email: ME.email }, body: t.body, createdAt: '2026-01-02T10:00:00Z',
  parentId: t.parentId ?? null, replies: t.replies ?? [], version: null, resolved: t.resolved ? { by: { id: ME.id, name: ME.name, email: ME.email }, at: '2026-01-03T10:00:00Z', version: null } : null,
  via: null, anchor: t.anchor ?? null, changeRequest: !!t.changeRequest, mentions: [], reactions: [], editedAt: null,
})

async function comments(req, res, url) {
  const store = storeOf(req)
  const parts = url.pathname.split('/').filter(Boolean)
  if (req.method === 'GET' && parts.length === 2) {
    const limit = Number(url.searchParams.get('limit') || 50)
    const from = Number(url.searchParams.get('cursor') || 0)
    store.listed.push({ limit, cursor: url.searchParams.get('cursor') })
    const page = store.threads.slice(from, from + limit)
    const more = from + limit < store.threads.length
    return json(res, 200, { items: page.map(thread), nextCursor: more ? String(from + limit) : null })
  }
  if (req.method === 'POST' && parts.length === 2) {
    const b = await readBody(req)
    if (!b || typeof b.body !== 'string' || !b.body.trim()) return json(res, 400, { title: 'Invalid body', detail: 'body is required' })
    store.posted.push(b)
    if (b.anchor !== undefined && b.anchor !== null) {
      const a = b.anchor
      const bad = Object.keys(a).some((k) => !ANCHOR_KEYS.includes(k)) || typeof a.path !== 'string' || !a.path.startsWith('/') || typeof a.selector !== 'string' || !a.selector || typeof a.tag !== 'string'
      if (bad || b.parentId) return json(res, 400, { title: 'Invalid anchor', detail: 'anchor must be {path, selector, tag, text}' })
    }
    const t = { id: 'T' + String(++store.seq).padStart(25, '0'), number: store.threads.length + 1, body: b.body.trim(), anchor: b.anchor ?? null, changeRequest: !!b.changeRequest }
    store.threads.push(t)
    return json(res, 201, thread(t))
  }
  const t = store.threads.find((x) => x.id === parts[2])
  if (!t) return json(res, 404, { title: 'Not found' })
  if (parts[3] === 'resolved') {
    t.resolved = req.method === 'PUT'
    return json(res, 200, thread(t))
  }
  if (req.method === 'DELETE') {
    store.threads = store.threads.filter((x) => x !== t)
    return json(res, 204)
  }
  return json(res, 405, { title: 'Method not allowed' })
}

createServer(async (req, res) => {
  const url = new URL(req.url, 'http://x')
  if (url.pathname === '/_dropshelf/me') return json(res, 200, ME)
  if (url.pathname.startsWith('/_dropshelf/comments') && url.pathname !== '/_dropshelf/comments.js') return comments(req, res, url)
  if (url.pathname === '/__test/reset') {
    stores.delete(/(?:^|; )sid=([^;]+)/.exec(req.headers.cookie ?? '')?.[1] ?? 'default')
    return json(res, 200, {})
  }
  if (url.pathname === '/__test/seed') {
    const store = storeOf(req)
    for (const t of (await readBody(req)) ?? []) store.threads.push({ id: 'T' + String(++store.seq).padStart(25, '0'), number: store.threads.length + 1, body: 'seeded', ...t })
    return json(res, 200, {})
  }
  if (url.pathname === '/__test/state') {
    const store = storeOf(req)
    return json(res, 200, { posted: store.posted, listed: store.listed, threads: store.threads })
  }
  // The dashboard's host on any port, as internal/serve's frameAncestors allows.
  const headers = { 'Content-Security-Policy': "frame-ancestors 'self' http://localhost:*", 'Cache-Control': 'no-store' }
  if (url.pathname === '/_dropshelf/pins.js') {
    // Read on every request, so a test run always has the script as it is on disk.
    return res.writeHead(200, { ...headers, 'Content-Type': types['.js'] }).end(readFileSync(script))
  }
  if (url.pathname === '/_dropshelf/comments.js') {
    return res.writeHead(200, { ...headers, 'Content-Type': types['.js'] }).end(readFileSync(widget))
  }
  let path = url.pathname === '/' ? '/index.html' : url.pathname
  if (!extname(path)) path += '.html'
  const v = url.searchParams.get('v')
  let body = (v && read('drop', path.replace(/\.html$/, `.v${v}.html`))) || read('drop', path)
  if (!body) return res.writeHead(404, headers).end('not found')
  if (req.headers['sec-fetch-dest'] === 'iframe') {
    // /pathy names the dashboard by an address with a path, which the script must reduce to its origin.
    const named = path === '/pathy.html' ? DASH + '/some/page' : DASH
    const tag = `<script src="/_dropshelf/pins.js" data-dashboard="${named}" defer></script>`
    const s = body.toString('utf8')
    body = Buffer.from(/<head(\s[^>]*)?>/i.test(s) ? s.replace(/<head(\s[^>]*)?>/i, (m) => m + tag) : tag + s)
  } else if (req.headers['sec-fetch-dest'] === 'document') {
    const tag = '<script src="/_dropshelf/pins.js" data-host defer></script><script src="/_dropshelf/comments.js" defer></script>'
    const s = body.toString('utf8')
    body = Buffer.from(/<head(\s[^>]*)?>/i.test(s) ? s.replace(/<head(\s[^>]*)?>/i, (m) => m + tag) : tag + s)
  }
  res.writeHead(200, { ...headers, 'Content-Type': types['.html'], Vary: 'Sec-Fetch-Dest' }).end(body)
}).listen(7112)

// The stranger: a page that, framed by a drop, tries to drive the pin script as if it were the dashboard.
createServer((req, res) => {
  res.writeHead(200, { 'Content-Type': types['.html'] }).end(`<!doctype html><script>
    for (const target of [parent, top]) {
      target.postMessage({ type: 'od:mode', on: true }, '*')
      target.postMessage({ type: 'od:pins', pins: [{ id: 'x', number: 1, resolved: false, selector: '#target', tag: 'p', text: '' }] }, '*')
    }
  </script>`)
}).listen(7113)

console.log('dashboard http://localhost:7111  drop http://127.0.0.1:7112  stranger http://127.0.0.1:7113')
