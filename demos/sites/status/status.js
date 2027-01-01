import dropshelf from '/_dropshelf/dropshelf.js'
const $ = (id) => document.getElementById(id)
const api = dropshelf.connect('demo-api')
const word = { operational: 'Operational', degraded: 'Degraded', down: 'Down' }
const statusWord = { investigating: 'Investigating', monitoring: 'Monitoring', resolved: 'Resolved' }
const when = (iso) =>
  new Date(iso).toLocaleString('en-US', {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
    timeZone: 'America/Los_Angeles',
  }) + ' PT'
const lasted = (m) => (m < 60 ? m + ' min' : Math.floor(m / 60) + ' h ' + (m % 60 ? (m % 60) + ' min' : ''))
let services = [],
  chosen = 'pairing'

// Everything the API answers is written as text, never as markup.
function el(tag, cls, text) {
  const node = document.createElement(tag)
  if (cls) node.className = cls
  if (text !== undefined) node.textContent = text
  return node
}

function fail(what, e) {
  $('error').hidden = false
  // The page gets a code and a status, never what the API said.
  $('error').textContent = what + ' ' + (e.detail || e.message) + (e.code ? ' (' + e.code + ')' : '')
}

// The list is drawn once. A choice then changes which button is pressed in place, so the keyboard's
// focus stays where it is.
function drawServices() {
  const list = $('services')
  list.replaceChildren()
  for (const s of services) {
    const item = el('li')
    const button = el('button')
    button.type = 'button'
    button.dataset.service = s.id
    button.append(el('span', 'dot ' + s.state), el('strong', '', s.name), el('span', 'state ' + s.state, word[s.state] ?? s.state))
    const meta = el('span', 'meta')
    meta.append(
      el('span', '', s.uptime.toFixed(2) + '% uptime'),
      el('span', '', s.state === 'down' ? 'No answer' : s.latency_ms + ' ms'),
      el('span', '', s.region),
    )
    button.append(meta)
    button.onclick = () => choose(s.id)
    item.append(button)
    list.append(item)
  }
  list.setAttribute('aria-busy', 'false')
  const bad = services.filter((s) => s.state !== 'operational')
  const overall = $('overall')
  overall.className = bad.some((s) => s.state === 'down') ? 'down' : bad.length ? 'degraded' : 'operational'
  overall.replaceChildren(
    el('strong', '', bad.length ? bad.length + ' of ' + services.length + ' services need attention' : 'All services are operational'),
    el('span', '', bad.map((s) => s.name + ' is ' + (word[s.state] ?? s.state).toLowerCase()).join(' · ')),
  )
}

function mark() {
  for (const button of $('services').querySelectorAll('button')) {
    const on = button.dataset.service === chosen
    button.classList.toggle('on', on)
    button.setAttribute('aria-pressed', on)
  }
}

// asked numbers the requests for incidents, so an answer that comes back after a later choice
// changes nothing on the page.
let asked = 0
async function choose(id) {
  const mine = ++asked
  chosen = id
  mark()
  const service = services.find((s) => s.id === id)
  $('chosen').textContent = service ? service.name : id
  // The link to the incident demo is not on the page where that demo is not installed.
  const follow = $('follow')
  if (follow) follow.hidden = id !== 'pairing'
  $('error').hidden = true
  const list = $('incidents')
  // The last service's incidents never stand under this one's name.
  list.replaceChildren()
  list.setAttribute('aria-busy', 'true')
  try {
    // The visitor's choice fills one part of the call's path: /v1/services/<service>/incidents.
    const answer = await api.run('incidents', { service: id })
    if (mine !== asked) return
    if (!answer.result.length) list.append(el('li', 'none', 'No incidents.'))
    for (const incident of answer.result) {
      const item = el('li')
      const head = el('div', 'line')
      head.append(el('span', 'tag ' + incident.status, statusWord[incident.status] ?? incident.status), el('code', '', incident.id), el('time', '', when(incident.started_at)))
      item.append(head, el('strong', '', incident.title), el('p', '', incident.summary), el('span', 'meta', 'Lasted ' + lasted(incident.minutes).trim()))
      list.append(item)
    }
  } catch (e) {
    if (mine === asked) fail('Could not read the incidents.', e)
  } finally {
    if (mine === asked) list.setAttribute('aria-busy', 'false')
  }
}

async function load() {
  $('error').hidden = true
  try {
    const answer = await api.run('services')
    services = answer.result
    drawServices()
    $('origin').textContent = 'Read from the demo status API through two named calls.'
    $('source').textContent =
      'HTTP API · demo-api · ' +
      services.length +
      ' services read at ' +
      new Date(answer.fetchedAt).toLocaleTimeString('en-US', { timeZone: 'America/Los_Angeles', hour: 'numeric', minute: '2-digit' }) +
      ' PT. Answers are cached, so a refresh shows the same time until the cache runs out.'
    await choose(services.some((s) => s.id === chosen) ? chosen : services[0]?.id)
  } catch (e) {
    $('origin').textContent = 'The demo status API did not answer.'
    $('services').setAttribute('aria-busy', 'false')
    $('incidents').setAttribute('aria-busy', 'false')
    fail('Could not read the services.', e)
  }
}
$('refresh').onclick = load
load()
