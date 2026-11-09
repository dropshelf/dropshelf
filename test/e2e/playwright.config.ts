import { defineConfig, devices } from '@playwright/test'
import { baseURL } from './lib/urls'

// Chromium and Firefox run by default; make e2e E2E_PROJECT=<name> runs one of them, which is how
// pull requests run Chromium and the nightly runs Firefox. WebKit is opt-in (spec 16): on older macOS
// it needs a hosts entry for the *.localhost drop names this suite drives, so including it by default
// would fail runs for a reason that has nothing to do with the server.
const projects = [
  { name: 'chromium', use: { ...devices['Desktop Chrome'] } },
  { name: 'firefox', use: { ...devices['Desktop Firefox'] } },
]
if (process.env.E2E_WEBKIT === '1') projects.push({ name: 'webkit', use: { ...devices['Desktop Safari'] } })

export default defineConfig({
  testDir: './tests',
  timeout: 90_000,
  expect: { timeout: 15_000 },
  // One worker and no parallelism: every test signs in as one of two fixed identities and the admin
  // views everyone's drops, so concurrent runs would see each other's rows.
  fullyParallel: false,
  workers: 1,
  // Zero everywhere, continuous integration included. A retry is the mechanism by which a flake
  // stops being visible, and neither timing dependency in this suite justifies one: the stack is a
  // single replica, so the replica that handles a delete invalidates its own slug cache at once
  // (internal/server/app.go), and make e2e waits for /readyz through Task 12's polling before the
  // first test, so startup is not a race either. A test that passes only sometimes here is a defect
  // to report.
  retries: 0,
  reporter: process.env.CI ? [['github'], ['html', { open: 'never' }]] : [['list']],
  use: {
    baseURL,
    trace: 'retain-on-failure',
  },
  projects,
})
