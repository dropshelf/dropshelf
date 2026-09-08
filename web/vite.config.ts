/// <reference types="vitest/config" />
import { mkdirSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig, type Plugin, type ProxyOptions } from 'vite'

// The Go binary embeds this directory, which is outside the Vite root.
const embedDir = '../internal/web/dist'

// Vite empties the output directory before it writes, and the committed .gitkeep goes with it. That
// file is what keeps //go:embed all:dist satisfiable in a checkout with no build, so it is put back
// after every build rather than only by make web.
const keepEmbedDirectory = (): Plugin => ({
  name: 'dropshelf:keep-embed-directory',
  apply: 'build',
  closeBundle() {
    const dir = resolve(import.meta.dirname, embedDir)
    mkdirSync(dir, { recursive: true })
    writeFileSync(resolve(dir, '.gitkeep'), '')
  },
})

// In development Vite proxies the API and auth routes to the Go server. The target is the loopback
// address, because Node's resolver does not special-case *.localhost the way browsers do. The incoming
// Host header (drop.localhost:5173) is passed through unchanged, which the server classifies as the
// control plane, and Origin is rewritten to publicBaseURL's origin because the CSRF rule compares the
// two and the Vite port is not it. Open http://drop.localhost:5173 in the browser.
const backend = process.env.DROPSHELF_BACKEND ?? 'http://127.0.0.1:8080'
const origin = process.env.DROPSHELF_PUBLIC_ORIGIN ?? 'http://drop.localhost:8080'

// Object.fromEntries drops the contextual type of each entry, so the record is annotated and each
// entry satisfies ProxyOptions: without that, the configure callback's parameter is an implicit any.
const proxy: Record<string, ProxyOptions> = Object.fromEntries(
  ['/api', '/auth', '/docs', '/openapi.json', '/llms.txt'].map((path) => [
    path,
    {
      target: backend,
      changeOrigin: false,
      configure: (proxyServer) => {
        proxyServer.on('proxyReq', (proxyReq) => proxyReq.setHeader('Origin', origin))
      },
    } satisfies ProxyOptions,
  ]),
)

export default defineConfig({
  plugins: [react(), tailwindcss(), keepEmbedDirectory()],
  build: {
    // emptyOutDir is explicit because outDir is outside the Vite root, which Vite otherwise refuses
    // to empty.
    outDir: embedDir,
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    port: 5173,
    host: '127.0.0.1',
    proxy,
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./vitest.setup.ts'],
    css: false,
  },
})
