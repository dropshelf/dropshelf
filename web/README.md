# dropshelf dashboard

A Vite build of React and TypeScript. `npm run build` writes into `../internal/web/dist`, which the
Go binary embeds and serves at the control-plane root; `internal/web` serves a placeholder page
instead when that directory holds no build, so nothing in the Go build depends on Node.

Everything here is driven from the repository root:

| command | what it does |
| --- | --- |
| `make web-deps` | `npm ci`, from the committed lockfile |
| `make web` | the production build, into `../internal/web/dist` |
| `make web-test` | Vitest, once |
| `make web-lint` | Oxlint and `tsc` |
| `make dev` | the Go server on 8080 and Vite on 5173 together |

Under `make dev`, open <http://drop.localhost:5173> rather than 127.0.0.1: the Go server decides
whether a request is the control plane or a site from its `Host` header, and Vite passes that header
through to it. `vite.config.ts` proxies `/api`, `/auth` and the discovery routes to
`http://127.0.0.1:8080` and rewrites `Origin` on the way, because the server's CSRF rule compares
`Origin` against its configured public origin and the Vite port is not it. Both are overridable with
`DROPSHELF_BACKEND` and `DROPSHELF_PUBLIC_ORIGIN`.
