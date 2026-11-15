<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.png">
    <img src="docs/assets/logo-light.png" alt="dropshelf" height="60">
  </picture>
</p>

<p align="center">
  <b>dropshelf is an AI-native open-source internal hosting platform: drop a folder or ask your AI
  agent over MCP, and get a website behind your company login.</b>
</p>

<p align="center">
  <a href="https://dropshelf.ai">Website</a> ·
  <a href="https://dropshelf.ai/docs">Docs</a> ·
  <a href="https://dropshelf.ai/llms.txt">llms.txt</a> ·
  <a href="https://github.com/dropshelf/dropshelf/releases">Releases</a>
</p>

<p align="center">
  <a href="https://github.com/dropshelf/dropshelf/releases"><img alt="Release" src="https://img.shields.io/github/v/release/dropshelf/dropshelf?include_prereleases&sort=semver"></a>
  <a href="https://github.com/dropshelf/dropshelf/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/dropshelf/dropshelf/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: Apache-2.0" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<!-- TODO: a 20 to 30 second GIF, about 1200 px wide and under 5 MB: an agent is asked for a
     dashboard, publishes it over MCP, the link opens behind sign-in, a colleague pins a comment,
     the agent republishes. Save it as docs/assets/demo.gif and uncomment the line below. -->
<!-- ![An agent publishes a dashboard, a colleague comments on it, and the agent publishes the fix](docs/assets/demo.gif) -->

Your agents make dashboards, reports and prototypes all day. dropshelf is where they go so the rest
of the company can open them: each one becomes a **drop**, a site at `https://<name>.drop.example.com`
that only signed-in colleagues can reach, and that cleans itself up when its retention runs out.

## Why dropshelf

- **Behind your login.** Sign-in through your OIDC provider. Every drop is visible to members only,
  or restricted to the people you add as viewers or editors.
- **In your infrastructure.** Your Kubernetes, your Postgres, your S3, GCS or Azure bucket. Pages,
  data and uploads never leave the company.
- **Built for agents.** An MCP server with OAuth sign-in, an Agent Skill, a CLI and an OpenAPI 3.1
  API. Claude Code, Codex, Cursor and anything else can publish, read feedback and fix it.
- **More than static pages.** A drop knows who is visiting, can save and sync data live with no
  backend of its own, take uploads, and query company data sources through connectors.
- **Cleans up after itself.** Every drop has a retention period. What nobody kept expires, so
  there is no forgotten service to turn off.

## Quick start

You need Docker and `make`. No Node: the image carries the built dashboard.

```bash
git clone https://github.com/dropshelf/dropshelf && cd dropshelf
make compose-up
```

Open <http://drop.localhost:8080> and drop the folder `test/fixtures/site` onto the drop zone. The
stack comes with demo drops, among them a live all-hands Q&A board at
<http://demo-all-hands.drop.localhost:8080>. This stack runs without sign-in; `make compose-dex`
runs the same thing behind a real OIDC login. [Running locally](docs/running-locally.md) has both
stacks, the demo accounts and what to do if `*.localhost` does not resolve.

To run it for real, install the Helm chart:

```bash
helm install dropshelf oci://ghcr.io/dropshelf/charts/dropshelf --version <version> \
  -n dropshelf --create-namespace -f values.yaml
```

[Deploying dropshelf](docs/deployment.md) covers the identity provider, the bucket, every
configuration key and a single-host setup without Kubernetes.

## Connect your agent

In the dashboard, **Connect an agent** gives you the line for your instance. For Claude Code:

```bash
claude mcp add --transport http -s user dropshelf https://drop.example.com/mcp
```

You approve the sign-in in your browser, and there is no token to paste. Then ask your agent for
something: *"Build a dashboard of last week's deploys and put it on dropshelf for 30 days."*

Agents without MCP use the CLI (`curl -fsSL https://drop.example.com/install.sh | sh`) or the REST
API, where the whole lifecycle is three calls with a personal access token:

```bash
curl -sS -X POST "$DROPSHELF_URL/api/v1/drops?type=site&slug=lunch-votes&retention=30d" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/zip" --data-binary @site.zip
curl -sS "$DROPSHELF_URL/api/v1/deploys/$DEPLOY_ID?wait=30s" -H "Authorization: Bearer $DROPSHELF_TOKEN"
curl -sS -X DELETE "$DROPSHELF_URL/api/v1/drops/lunch-votes" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

Every instance serves its own guides, so they always match the running version: `/docs/agents.md`
for agents, `/docs/platform.md` for building interactive drops, `/openapi.json` and `/llms.txt`.
The same agent guide ships as an Agent Skill in [`skills/dropshelf`](skills/dropshelf/SKILL.md).

## What it is for

**Good for** anything worth sharing and not worth deploying: agent-made dashboards and reports,
build previews, coverage reports, design prototypes, small team tools like a Q&A board or a sign-up
sheet.

**Not for** public websites (every visitor is a signed-in member) or long-running applications with
a server of their own (a drop is files, plus the data and connector APIs the platform provides).

## Features

- **Publishing** from the dashboard, the CLI, MCP or the API, as a folder or a zip.
- **Versions.** Every publish is immutable. Publish later, roll back to any kept version, and open
  any version at its own preview address.
- **Feedback.** Comments, likes and bookmarks, and comment pins on an exact spot of the page that
  the agent which built the drop can read, answer and resolve.
- **Sharing.** Members-only or restricted to named people, as viewers or editors.
- **The site platform.** `dropshelf.me()` for the visitor, JSON collections with live sync, file
  uploads, and queries against company data sources.
- **The CLI.** `push`, `publish` and `pull` with change detection, plus comments, sharing, data and
  uploads from the terminal. Signed releases for macOS, Linux and Windows.
- **For admins.** Members, every drop, instance-wide limits, retention presets, connectors.

## Documentation

| | |
| --- | --- |
| [Using dropshelf](docs/user-guide.md) | Publishing, versions, comments, sharing, tokens, admin. |
| [Deploying dropshelf](docs/deployment.md) | Kubernetes, Helm, OIDC, storage, configuration reference, upgrades. |
| [Runbook](docs/runbook.md) | Operating an instance and fixing what goes wrong. |
| [Architecture](docs/architecture.md) | How deploys, caches, hosts, cookies and the reaper work. |
| [Security](SECURITY.md) | The threat model, the defences, accepted risks and how to report a vulnerability. |
| [Versioning](docs/versioning.md) | What each kind of release promises. |
| [Docs site](https://dropshelf.ai/docs) | The CLI, the REST API and every MCP tool. |

## Contributing

Issues and pull requests are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains the toolchain,
the Make targets and how to run the tests.

## License

[Apache-2.0](LICENSE).
