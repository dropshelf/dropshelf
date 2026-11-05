import { defineConfig, devices } from '@playwright/test'

// The pin script runs in every engine the viewer supports, so all three run here. The harness is two
// local origins and a third for a stranger's frame (server.mjs), so no hosts entry is needed.
export default defineConfig({
  testDir: '.',
  testMatch: '*.spec.ts',
  timeout: 30_000,
  expect: { timeout: 5_000 },
  retries: 0,
  reporter: process.env.CI ? [['github']] : [['list']],
  use: { baseURL: 'http://localhost:7111', trace: 'retain-on-failure' },
  webServer: { command: 'node server.mjs', url: 'http://localhost:7111/', reuseExistingServer: !process.env.CI },
  projects: [
    { name: 'chromium', use: { ...devices['Desktop Chrome'] } },
    { name: 'firefox', use: { ...devices['Desktop Firefox'] } },
    { name: 'webkit', use: { ...devices['Desktop Safari'] } },
  ],
})
