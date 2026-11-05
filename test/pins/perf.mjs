// Measures the pin script's drawing (design 2026-10-24 section 14 calls document-coordinate drawing
// unproven): 10, 100 and 300 texted pins while the page scrolls continuously for 3 seconds, in each
// engine: with pins on elements in normal flow, with pins on a sticky header, which take the per-frame
// path, and on a page that changes a style attribute every frame, which makes the script lay pins out
// again every frame. Prints the mean frames a second. A measurement, not a test: run it by hand with
// node perf.mjs.
import { chromium, firefox, webkit } from '@playwright/test'
import './server.mjs'

const DROP = 'http://127.0.0.1:7112'
const texts = ['Revenue 4.2 M', 'Orders 1 284', 'Churn 212']
const flow = (n) => Array.from({ length: n }, (_, i) => ({ id: 'p' + i, number: i + 1, resolved: false, selector: 'body > main > div:nth-of-type(' + ((i % 3) + 1) + ')', tag: 'div', text: texts[i % 3] }))
const busy = (n) => Array.from({ length: n }, (_, i) => ({ id: 'b' + i, number: i + 1, resolved: false, selector: 'body > main > div:nth-of-type(' + ((i % 3) + 1) + ')', tag: 'div', text: texts[i % 3] }))
const sticky = (n) => Array.from({ length: n }, (_, i) => ({ id: 's' + i, number: i + 1, resolved: false, selector: '#title', tag: 'b', text: 'Sales dashboard' }))

for (const [name, type] of [['chromium', chromium], ['firefox', firefox], ['webkit', webkit]]) {
  const browser = await type.launch()
  for (const [kind, make, path] of [['flow', flow, '/'], ['sticky', sticky, '/'], ['busy', busy, '/busy']]) {
    // A page of its own per kind, so no run inherits another's frame.
    const page = await browser.newPage()
    await page.goto('http://localhost:7111/')
    await page.evaluate((p) => window.dash.open(p), path)
    await page.waitForFunction(() => window.dash.ready)
    const frame = page.frames().find((f) => f.url().startsWith(DROP))
    for (const count of [10, 100, 300]) {
      await page.evaluate((p) => window.dash.pins(p), make(count))
      await page.waitForTimeout(300)
      const fps = await frame.evaluate(() => new Promise((resolve) => {
        scrollTo(0, 0)
        const t0 = performance.now()
        let frames = 0
        let dir = 1
        const step = (now) => {
          frames++
          if (scrollY > 1200) dir = -1
          if (scrollY <= 0) dir = 1
          scrollBy(0, 8 * dir)
          if (now - t0 < 3000) requestAnimationFrame(step)
          else resolve((frames * 1000) / (now - t0))
        }
        requestAnimationFrame(step)
      }))
      console.log(`${name} ${kind} ${count} pins: ${fps.toFixed(1)} frames a second`)
    }
    await page.close()
  }
  await browser.close()
}
process.exit(0)
