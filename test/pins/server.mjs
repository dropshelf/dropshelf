// The pin script's test harness. Three origins on three ports: the stand-in dashboard at
// http://localhost:7111 (and again at http://localhost:7114, a development dashboard on another port), the drop host at http://127.0.0.1:7112, and a stranger at
// http://127.0.0.1:7113 whose page a drop can frame. The drop host adds the real pin script to HTML
// only when the request says it is framed (Sec-Fetch-Dest: iframe), right after <head>, the way
// internal/serve does, and limits framing to the dashboard. /?v=2 serves a page's .v2.html copy,
// which stands in for a deploy.
import { createServer } from 'node:http'
import { readFileSync, existsSync } from 'node:fs'
import { join, extname } from 'node:path'

const here = new URL('.', import.meta.url).pathname
const script = join(here, '../../internal/serve/pins_assets/pins.js')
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

createServer((req, res) => {
  const url = new URL(req.url, 'http://x')
  // The dashboard's host on any port, as internal/serve's frameAncestors allows.
  const headers = { 'Content-Security-Policy': "frame-ancestors 'self' http://localhost:*", 'Cache-Control': 'no-store' }
  if (url.pathname === '/_dropshelf/pins.js') {
    // Read on every request, so a test run always has the script as it is on disk.
    return res.writeHead(200, { ...headers, 'Content-Type': types['.js'] }).end(readFileSync(script))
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
