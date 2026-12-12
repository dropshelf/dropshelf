import { test, expect, type Page } from '@playwright/test'

const DROP = 'http://127.0.0.1:7112'
const HINT = 'Click the part you mean · Esc to stop'

type Seed = { body?: string; changeRequest?: boolean; resolved?: boolean; anchor?: Record<string, unknown> | null }
type Posted = { body: string; changeRequest?: boolean; anchor?: Record<string, unknown> }

let sid = 0
test.beforeEach(async ({ context }, info) => {
  sid++
  await context.addCookies([{ name: 'sid', value: `${info.workerIndex}-${info.project.name}-${Date.now()}-${sid}`, url: DROP }])
})

const seed = (page: Page, list: Seed[]) => page.request.post(DROP + '/__test/seed', { data: list })
const state = async (page: Page) =>
  (await (await page.request.get(DROP + '/__test/state')).json()) as { posted: Posted[]; listed: { limit: number; cursor: string | null }[]; threads: { id: string }[] }

const anchor = (path: string, selector: string, tag: string, text: string) => ({ path, selector, tag, text })

async function openDrop(page: Page, path = '/') {
  const [p, hash] = path.split('#')
  await page.goto(DROP + p + (p.includes('?') ? '&' : '?') + 'od-test=1' + (hash === undefined ? '' : '#' + hash))
  await page.locator('dropshelf-comments .launcher .badge').filter({ hasNotText: '…' }).waitFor()
}

const launcher = (page: Page) => page.locator('dropshelf-comments .launcher')
const panel = (page: Page) => page.locator('dropshelf-comments .panel')
const composer = (page: Page) => page.locator('dropshelf-comments .composer textarea')
const markers = (page: Page) => page.locator('dropshelf-pins .pin')
const hint = (page: Page) => page.locator('dropshelf-comments').getByText(HINT, { exact: true })

async function openPanel(page: Page) {
  await launcher(page).click()
  await expect(panel(page)).toBeVisible()
}

async function clickAt(page: Page, selector: string) {
  const box = (await page.locator(selector).first().boundingBox())!
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2)
}

async function pick(page: Page, selector: string) {
  await panel(page).getByRole('button', { name: 'Pin to page' }).or(panel(page).getByRole('button', { name: 'Pin elsewhere' })).click()
  await expect(hint(page)).toBeVisible()
  await page.mouse.move(5, 5)
  await clickAt(page, selector)
}

test('Escape stops picking and the draft is kept', async ({ page }) => {
  await openDrop(page)
  await openPanel(page)
  await composer(page).fill('Make this clearer')
  await panel(page).getByRole('button', { name: 'Pin to page' }).click()
  await expect(hint(page)).toBeVisible()
  await expect(panel(page)).toBeHidden()
  await page.mouse.move(60, 160)
  await page.keyboard.press('Escape')
  await expect(hint(page)).toBeHidden()
  await expect(panel(page)).toBeVisible()
  await expect(composer(page)).toHaveValue('Make this clearer')
  await expect(composer(page)).toBeFocused()
  await expect(page.locator('dropshelf-comments .chip')).toHaveCount(0)
  expect((await state(page)).posted).toEqual([])
})

for (const width of [320, 390, 1365]) {
  test(`picking instructions and composer controls fit a ${width}px viewport`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 })
    await openDrop(page)
    await openPanel(page)
    await panel(page).getByRole('button', { name: 'Pin to page' }).click()
    await expect(hint(page)).toBeVisible()
    const layout = await hint(page).evaluate((element) => {
      const box = element.getBoundingClientRect()
      return { x: box.x, right: box.right, height: box.height, lineHeight: Number.parseFloat(getComputedStyle(element).lineHeight) }
    })
    expect(layout.x).toBeGreaterThanOrEqual(0)
    expect(layout.right).toBeLessThanOrEqual(width)
    expect(layout.height).toBeLessThanOrEqual(layout.lineHeight * 2 + 1)
    const stop = page.locator('dropshelf-comments').getByRole('button', { name: 'Stop', exact: true })
    await expect(stop).toBeVisible()
    await stop.click()
    await expect(hint(page)).toBeHidden()
    await expect(panel(page)).toBeVisible()
    for (const control of await panel(page).locator('.row button, .row label').all()) {
      const bounds = await control.boundingBox()
      expect(bounds).not.toBeNull()
      expect(bounds?.x).toBeGreaterThanOrEqual(0)
      expect((bounds?.x ?? 0) + (bounds?.width ?? 0)).toBeLessThanOrEqual(width)
    }
  })
}

test('a pick is not a click on the page, shows as a chip, can be removed, and posts as the native anchor', async ({ page }) => {
  await openDrop(page)
  await openPanel(page)
  await composer(page).fill('The March bar looks off')
  await pick(page, '#chart .bar:nth-of-type(3)')
  expect(await page.evaluate(() => document.body.dataset.clicked)).toBeUndefined()
  const chip = page.locator('dropshelf-comments .chip')
  await expect(chip).toContainText('Mar')
  await expect(composer(page)).toHaveValue('The March bar looks off')

  await chip.getByRole('button', { name: 'Remove the selected spot' }).click()
  await expect(chip).toHaveCount(0)
  await pick(page, '#chart .bar:nth-of-type(3)')
  await expect(chip).toContainText('Mar')

  await panel(page).getByRole('button', { name: 'Post' }).click()
  await expect(markers(page)).toHaveCount(1)
  await expect(markers(page).first()).toHaveText('1')
  await expect(chip).toHaveCount(0)

  const { posted } = await state(page)
  expect(posted).toHaveLength(1)
  expect(posted[0].body).toBe('The March bar looks off')
  expect(posted[0].anchor).toMatchObject({ path: '/', tag: 'div', text: 'Mar' })
  expect(posted[0].anchor!.selector).toContain('#chart')
  expect(Object.keys(posted[0].anchor!).sort()).toEqual(['box', 'path', 'point', 'selector', 'tag', 'text', 'width'])

  await page.reload()
  await expect(markers(page)).toHaveCount(1)
  await markers(page).first().click()
  const thread = page.locator('dropshelf-comments .thread[data-thread]')
  await expect(panel(page)).toBeVisible()
  await expect(thread).toContainText('The March bar looks off')
  await expect(thread).toHaveClass(/active/)
})

test('a comment without a pick posts without an anchor', async ({ page }) => {
  await openDrop(page)
  await openPanel(page)
  await composer(page).fill('A general remark')
  await panel(page).getByRole('button', { name: 'Post' }).click()
  await expect(panel(page).getByText('A general remark')).toBeVisible()
  expect((await state(page)).posted).toEqual([{ body: 'A general remark', changeRequest: false }])
  await expect(markers(page)).toHaveCount(0)
})

test('the pin button next to the launcher starts picking, and a pick opens the panel', async ({ page }) => {
  await openDrop(page)
  await page.getByRole('button', { name: 'Pin a comment to the page' }).click()
  await expect(hint(page)).toBeVisible()
  await expect(panel(page)).toBeHidden()
  await page.mouse.move(5, 5)
  await clickAt(page, '.legend')
  await expect(panel(page)).toBeVisible()
  await expect(page.locator('dropshelf-comments .chip')).toContainText('Sales and campaign months')
  await expect(composer(page)).toBeFocused()
})

test('Stop and the launcher also end picking', async ({ page }) => {
  await openDrop(page)
  await page.getByRole('button', { name: 'Pin a comment to the page' }).click()
  await page.locator('dropshelf-comments').getByRole('button', { name: 'Stop' }).click()
  await expect(hint(page)).toBeHidden()
  await expect(panel(page)).toBeHidden()
  await expect(page.getByRole('button', { name: 'Pin a comment to the page' })).toBeFocused()
  await page.getByRole('button', { name: 'Pin a comment to the page' }).click()
  await launcher(page).click()
  await expect(hint(page)).toBeHidden()
  await expect(panel(page)).toBeVisible()
})

test('the composer stays reachable while picking: the launcher is above the page catcher', async ({ page }) => {
  await openDrop(page)
  await page.getByRole('button', { name: 'Pin a comment to the page' }).click()
  const l = (await launcher(page).boundingBox())!
  const top = await page.evaluate(([x, y]) => {
    const e = document.elementFromPoint(x, y)
    return e ? e.localName : null
  }, [l.x + l.width / 2, l.y + l.height / 2])
  expect(top).toBe('dropshelf-comments')
})

test('a page change drops the picked spot, and the next post carries no anchor (hash route)', async ({ page }) => {
  await openDrop(page, '/spa#/a')
  await openPanel(page)
  await composer(page).fill('About A')
  await pick(page, '.a-text')
  const chip = page.locator('dropshelf-comments .chip')
  await expect(chip).toContainText('Only on A')
  await page.locator('#to-b').click({ force: true })
  await expect(chip).toHaveCount(0)
  await expect(panel(page).getByRole('status').filter({ hasText: 'Pick it again' })).toBeVisible()
  await expect(composer(page)).toHaveValue('About A')
  await panel(page).getByRole('button', { name: 'Post' }).click()
  await expect(panel(page).getByText('About A')).toBeVisible()
  const { posted } = await state(page)
  expect(posted).toHaveLength(1)
  expect(posted[0].anchor).toBeUndefined()
})

test('a page change drops the picked spot (history.pushState to another path)', async ({ page }) => {
  await openDrop(page, '/spa#/a')
  await openPanel(page)
  await composer(page).fill('About A')
  await pick(page, '.a-text')
  const chip = page.locator('dropshelf-comments .chip')
  await expect(chip).toBeVisible()
  await page.evaluate(() => history.pushState({}, '', '/spa/other'))
  await expect(chip).toHaveCount(0)
  await panel(page).getByRole('button', { name: 'Post' }).click()
  await expect(panel(page).getByText('About A')).toBeVisible()
  expect((await state(page)).posted[0].anchor).toBeUndefined()
  await page.goBack()
  await expect(page).toHaveURL(/\/spa\?od-test=1#\/a/)
})

test('going back to the route restores its markers and a pick can be made again', async ({ page }) => {
  await openDrop(page, '/spa#/a')
  await seed(page, [
    { body: 'On A', anchor: anchor('/spa#/a', 'body > div > p', 'p', 'Only on A') },
    { body: 'On B', anchor: anchor('/spa#/b', 'body > div > p', 'p', 'Only on B') },
  ])
  await page.reload()
  await expect(markers(page)).toHaveCount(1)
  await expect(markers(page).first()).toHaveText('1')
  await page.locator('#to-b').click()
  await expect(markers(page)).toHaveCount(1)
  await expect(markers(page).first()).toHaveText('2')
  await page.goBack()
  await expect(markers(page).first()).toHaveText('1')
  await openPanel(page)
  await expect(page.locator('dropshelf-comments .thread').filter({ hasText: 'On B' }).locator('a.spot')).toHaveAttribute('href', DROP + '/spa#/b')
})

test('a pin on another path is a same-origin link only, never an off-site one', async ({ page }) => {
  await openDrop(page)
  await seed(page, [
    { body: 'Other', anchor: anchor('/spa#/b', 'p', 'p', '') },
    { body: 'Offsite one', anchor: anchor('//evil.example/x', 'p', 'p', '') },
    { body: 'Offsite two', anchor: anchor('/\\evil.example/x', 'p', 'p', '') },
  ])
  await openPanel(page)
  await launcher(page).click()
  await launcher(page).click()
  await expect(page.locator('dropshelf-comments .thread').filter({ hasText: 'Other' }).locator('a.spot')).toHaveAttribute('href', DROP + '/spa#/b')
  for (const text of ['Offsite one', 'Offsite two']) {
    const t = page.locator('dropshelf-comments .thread').filter({ hasText: text })
    await expect(t.locator('.spot')).toBeVisible()
    await expect(t.locator('a')).toHaveCount(0)
  }
  await expect(markers(page)).toHaveCount(0)
})

test('every page of comments is read, so a pin past the first 200 is still drawn', async ({ page }) => {
  const list: Seed[] = Array.from({ length: 230 }, (_, i) => ({ body: 'c' + i }))
  list[229] = { body: 'last', anchor: anchor('/', '#title', 'b', 'Sales dashboard') }
  await seed(page, list)
  await openDrop(page)
  await expect(markers(page)).toHaveCount(1)
  await expect(markers(page).first()).toHaveText('230')
  const { listed } = await state(page)
  expect(listed.map((l) => l.cursor)).toEqual([null, '200'])
  expect(listed.every((l) => l.limit === 200)).toBe(true)
})

test('pins past what the engine draws are said to be undrawn', async ({ page }) => {
  await seed(page, Array.from({ length: 1002 }, (_, i) => ({ body: 'p' + i, anchor: anchor('/', '#title', 'b', 'Sales dashboard') })))
  await openDrop(page)
  await expect(markers(page)).toHaveCount(1000)
  await openPanel(page)
  await expect(panel(page).getByText('This page has 1002 pins; the first 1000 are drawn.')).toBeVisible()
})

test('a resolved thread stays reachable from its grey marker', async ({ page }) => {
  await seed(page, [{ body: 'Fixed already', changeRequest: true, resolved: true, anchor: anchor('/', '#title', 'b', 'Sales dashboard') }])
  await openDrop(page)
  await expect(markers(page).first()).toHaveClass(/done/)
  await markers(page).first().click()
  await expect(panel(page)).toBeVisible()
  await expect(page.locator('dropshelf-comments .thread[data-thread]').getByText('Fixed already', { exact: true })).toBeVisible()
  await expect(page.locator('dropshelf-comments .folded')).toHaveCount(0)
})

test('a thread pin focuses its spot, and a spot that is gone says so', async ({ page }) => {
  await seed(page, [
    { body: 'Deep', anchor: anchor('/', '#deep', 'p', 'Footnote far down the page') },
    { body: 'Lost', anchor: anchor('/', '#nothing-here', 'div', 'No such text') },
  ])
  await openDrop(page)
  await expect(markers(page)).toHaveCount(1)
  await openPanel(page)
  const deep = page.locator('dropshelf-comments .thread').filter({ hasText: 'Deep' })
  const lost = page.locator('dropshelf-comments .thread').filter({ hasText: 'Lost' })
  await expect(lost.locator('.spot')).toContainText('not found')
  expect(await page.evaluate(() => scrollY)).toBe(0)
  await deep.locator('.spot').click()
  await expect.poll(() => page.evaluate(() => scrollY)).toBeGreaterThan(500)
  await lost.locator('.spot').click()
  await expect(lost.getByText('This spot is not on the page any more.', { exact: false })).toBeVisible()
})

test('the widget and the engine persist when the page replaces its body, and pins find their element again', async ({ page }) => {
  await seed(page, [{ body: 'Title', anchor: anchor('/', '#title', 'b', 'Sales dashboard') }])
  await openDrop(page)
  await expect(markers(page)).toHaveCount(1)
  await page.evaluate(() => {
    const b = document.createElement('body')
    b.innerHTML = '<header><b id="title">Sales dashboard</b></header><p>New body</p>'
    document.body.replaceWith(b)
  })
  await expect(launcher(page)).toBeVisible()
  await expect(markers(page)).toHaveCount(1)
  await openPanel(page)
})

test('two hosts at the end of the document settle: no mutation loop', async ({ page }) => {
  await openDrop(page)
  await page.evaluate(() => {
    window.hostMutations = 0
    new MutationObserver((r) => { window.hostMutations += r.length }).observe(document.documentElement, { childList: true })
    document.documentElement.appendChild(document.createElement('div'))
    document.body.replaceWith(document.body.cloneNode(true))
  })
  await page.waitForTimeout(600)
  expect(await page.evaluate(() => window.hostMutations)).toBeLessThan(10)
  const order = await page.evaluate(() => [...document.documentElement.children].map((c) => c.localName).filter((n) => n.startsWith('dropshelf')))
  expect(order).toEqual(['dropshelf-pins', 'dropshelf-comments'])
})

test('a page cannot drive the engine with messages, and a stranger frame cannot either', async ({ page }) => {
  await openDrop(page, '/forged')
  await page.waitForTimeout(500)
  await expect(page.locator('dropshelf-pins .catch')).toBeHidden()
  await expect(markers(page)).toHaveCount(0)
  await clickAt(page, '#target')
  await expect.poll(() => page.evaluate(() => document.body.dataset.clicked)).toBe('yes')
  expect(await page.evaluate(() => typeof window.__dropshelfPins?.connect)).toBe('function')
  expect(await page.evaluate(() => window.__dropshelfPins?.connect(document.body, () => {}))).toBeNull()
})

test('a dashboard frame still gets only the pins, never the widget', async ({ page }) => {
  await page.goto('/')
  await page.evaluate(() => window.dash.open('/?od-test=1'))
  await expect.poll(() => page.evaluate(() => window.dash.ready)).not.toBeNull()
  const frame = page.frames().find((f) => f.url().startsWith(DROP))!
  expect(await frame.evaluate(() => document.querySelectorAll('dropshelf-comments').length)).toBe(0)
  expect(await frame.evaluate(() => document.querySelectorAll('dropshelf-pins').length)).toBe(1)
})

declare global {
  interface Window {
    hostMutations: number
    __dropshelfPins?: { connect: (anchor: Element, emit: () => void) => unknown }
  }
}
