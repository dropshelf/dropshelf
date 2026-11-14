import { Copy } from 'lucide-react'
import { useId, useState } from 'react'
import { Link } from 'react-router'
import type { Instance } from '../../api/types'
import { useStored, type Codec } from '../../hooks/useStored'
import { useToast } from '../../hooks/useToast'
import { cn } from '../ui/cn'
import Badge from '../ui/Badge'
import Dialog from '../ui/Dialog'
import CliPanel from './CliPanel'
import { Command, Step, code } from './parts'

/** Via is how the member's agent uses dropshelf: the CLI, or an MCP client. */
type Via = 'cli' | 'mcp'

/** viaCodec reads only the two choices, so an old or foreign stored value opens on the CLI. */
const viaCodec: Codec<Via> = { read: (raw) => (raw === '"cli"' ? 'cli' : raw === '"mcp"' ? 'mcp' : undefined), write: (v) => JSON.stringify(v) }

/** Each choice: who it is for, and its advantage, shown as a badge in the card's corner. */
const vias: { key: Via; label: string; badge: string; hint: string }[] = [
  { key: 'cli', label: 'The dropshelf CLI', badge: 'Fastest', hint: 'For any agent with a terminal.' },
  { key: 'mcp', label: 'MCP', badge: 'Nothing to install', hint: 'For Claude Code, Codex and other MCP clients.' },
]

type ClientKey = 'claude' | 'codex-app' | 'codex-cli' | 'other'

const clients: { key: ClientKey; label: string; mono: string }[] = [
  { key: 'claude', label: 'Claude Code', mono: 'CC' },
  { key: 'codex-app', label: 'Codex app', mono: 'Cx' },
  { key: 'codex-cli', label: 'Codex CLI', mono: '>_' },
  { key: 'other', label: 'Other clients', mono: '…' },
]

/**
 * Panel is one client's instructions, rendered from what this instance says about itself. With OAuth
 * the member pastes the URL and signs in when a browser opens; without it they need a token, so the
 * same steps carry the header instead (design 2026-10-03 section 5.13).
 */
function Panel({ client, mcp }: { client: ClientKey; mcp: Instance['mcp'] }) {
  const url = mcp.url
  const tokensLink = (
    <Link to="/tokens" className="font-semibold text-brand underline underline-offset-[3px]">
      Tokens
    </Link>
  )
  const needToken = !mcp.oauth && (
    <Step n={1}>
      <p>Create a token on the {tokensLink} page and copy it. This instance does not offer sign-in for MCP clients, so the client sends the token instead.</p>
    </Step>
  )

  switch (client) {
    case 'claude':
      return mcp.oauth ? (
        <ol className="space-y-4">
          <Step n={1}>
            <p>Add dropshelf to Claude Code. <code className={code}>-s user</code> makes it available in every project, not only the folder you run this in.</p>
            <Command text={`claude mcp add --transport http -s user dropshelf ${url}`} label="Copy the add command" />
          </Step>
          <Step n={2}>
            <p>Sign in. A browser opens on dropshelf; approve, and you are done. Inside a Claude Code session, <code className={code}>/mcp</code> does the same.</p>
            <Command text="claude mcp login dropshelf" label="Copy the login command" />
          </Step>
          <Step n={3}>
            <p>Ask Claude to deploy something, for example: “Deploy this folder as a drop called lunch-votes.” The Code tab of the Claude desktop app uses the same setup.</p>
          </Step>
        </ol>
      ) : (
        <ol className="space-y-4">
          {needToken}
          <Step n={2}>
            <p>Add dropshelf to Claude Code with the token in place of <code className={code}>YOUR_TOKEN</code>.</p>
            <Command text={`claude mcp add --transport http -s user dropshelf ${url} --header "Authorization: Bearer YOUR_TOKEN"`} label="Copy the add command" />
          </Step>
        </ol>
      )
    case 'codex-app':
      return (
        <ol className="space-y-4">
          {needToken}
          <Step n={mcp.oauth ? 1 : 2}>
            <p>
              In the Codex app, open <strong>Settings</strong>, then <strong>MCP servers</strong>, then <strong>Add server</strong>. Name it <code className={code}>dropshelf</code> and choose <strong>Streamable HTTP</strong>.
            </p>
            <Command text={url} label="Copy the URL" />
          </Step>
          {mcp.oauth ? (
            <Step n={2}>
              <p>
                Choose <strong>Authenticate</strong>. A browser opens on dropshelf; approve, and you are done.
              </p>
            </Step>
          ) : (
            <Step n={3}>
              <p>
                Set <strong>Bearer token environment variable</strong> to <code className={code}>DROPSHELF_TOKEN</code>, and set that variable to your token where Codex runs.
              </p>
            </Step>
          )}
        </ol>
      )
    case 'codex-cli':
      return mcp.oauth ? (
        <ol className="space-y-4">
          <Step n={1}>
            <p>Add dropshelf to Codex.</p>
            <Command text={`codex mcp add dropshelf --url ${url}`} label="Copy the add command" />
          </Step>
          <Step n={2}>
            <p>Sign in. A browser opens on dropshelf; approve, and you are done.</p>
            <Command text="codex mcp login dropshelf" label="Copy the login command" />
          </Step>
        </ol>
      ) : (
        <ol className="space-y-4">
          {needToken}
          <Step n={2}>
            <p>
              Add dropshelf to Codex. It reads the token from <code className={code}>DROPSHELF_TOKEN</code>, so set that in your shell.
            </p>
            <Command text={`codex mcp add dropshelf --url ${url} --bearer-token-env-var DROPSHELF_TOKEN`} label="Copy the add command" />
          </Step>
        </ol>
      )
    case 'other':
      return (
        <div className="space-y-3 text-sm">
          <p>Any MCP client that speaks Streamable HTTP can connect to this address:</p>
          <Command text={url} label="Copy the URL" />
          <p>
            {mcp.oauth
              ? 'Clients that support OAuth sign-in can use it if an admin has allowed them. Every client can instead send a personal access token as '
              : 'Send a personal access token as '}
            <code className={code}>Authorization: Bearer</code>; create one on the {tokensLink} page. Scripts and CI should always use a token.
          </p>
        </div>
      )
  }
}

/** WhenItStops is the one thing a member needs later: what each client looks like when its sign-in ends. */
function WhenItStops({ client, oauth }: { client: ClientKey; oauth: boolean }) {
  if (!oauth || client === 'other') return null
  const text =
    client === 'claude'
      ? 'If dropshelf stops working, open /mcp in Claude Code: it shows “Needs authentication”, and choosing it signs you in again.'
      : client === 'codex-app'
        ? 'If dropshelf’s tools disappear from Codex, choose Authenticate again in the MCP server settings. Codex does not ask on its own.'
        : 'If dropshelf’s tools disappear from Codex, run codex mcp login dropshelf again. Codex does not ask on its own.'
  return <p className="rounded-card border bg-subtle p-3 text-sm text-muted-foreground">{text}</p>
}

/**
 * ConnectDialog is "Connect an agent" behind the AI ring: every command a member needs to use
 * dropshelf from Claude Code or Codex, with this instance's address already in it, so a first
 * connection is a paste and a click. The words and steps are the MCP OAuth design's (2026-10-03
 * section 5.13); the layout is the prototype's: the clients as a vertical tablist on the left, the
 * numbered steps on the right, the MCP address in the footer.
 */
export default function ConnectDialog({ open, onOpenChange, instance }: { open: boolean; onOpenChange: (o: boolean) => void; instance: Instance }) {
  const [client, setClient] = useState<ClientKey>('claude')
  const [via, setVia] = useStored<Via>('od.connect.via', 'cli', viaCodec)
  const id = useId()
  const toast = useToast()
  const mcp = instance.mcp

  async function copyAddress() {
    try {
      await navigator.clipboard.writeText(mcp.url)
      toast.show('Address copied')
    } catch {
      toast.show('Copy did not work')
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      size="xl"
      title="Connect an agent to DropShelf"
      description="Use dropshelf from your coding agent: it can list, deploy, publish and share your drops for you."
      footer={
        // The footer is MCP's: its address, and where sign-ins from MCP clients are listed.
        via === 'mcp' && (
        <div
          className="flex w-full flex-wrap items-center gap-3 text-xs text-muted-foreground"
          onClickCapture={(e) => {
            if ((e.target as HTMLElement).closest('a[href^="/"]')) onOpenChange(false)
          }}
        >
          <button type="button" aria-label="Copy the MCP address" onClick={() => void copyAddress()} className="inline-flex items-center gap-1.5 rounded-sm font-mono hover:text-foreground focus-ring">
            {mcp.url}
            <Copy aria-hidden="true" className="size-3.5" />
          </button>
          <span>· Streamable HTTP{mcp.oauth ? ' · OAuth sign-in' : ' · bearer token'}</span>
          {mcp.oauth && (
            <span className="ml-auto">
              Every app you sign in from is listed under{' '}
              <Link to="/tokens" className="font-semibold text-brand underline underline-offset-[3px]">
                Tokens
              </Link>
              , where you can sign it out.
            </span>
          )}
        </div>
        )
      }
    >
      <div role="radiogroup" aria-label="How should your agent use dropshelf?" className="mb-4 grid gap-2 sm:grid-cols-2">
        {vias.map((v) => (
          <label
            key={v.key}
            className={cn('flex cursor-pointer gap-3 rounded-md border p-3 text-sm has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-ring', via === v.key && 'border-brand bg-accent-soft')}
          >
            <input
              type="radio"
              name={`${id}-via`}
              value={v.key}
              checked={via === v.key}
              onChange={() => setVia(v.key)}
              aria-label={v.label}
              aria-describedby={`${id}-via-${v.key}-badge ${id}-via-${v.key}`}
              className="mt-0.5"
            />
            <span className="min-w-0 flex-1">
              <span className="flex items-start justify-between gap-2">
                <span aria-hidden="true" className="font-semibold">
                  {v.label}
                </span>
                <span id={`${id}-via-${v.key}-badge`} className="-mt-0.5 shrink-0">
                  <Badge tone="success">
                    {v.badge}
                    <span className="sr-only">.</span>
                  </Badge>
                </span>
              </span>
              <span id={`${id}-via-${v.key}`} className="block text-muted-foreground">
                {v.hint}
              </span>
            </span>
          </label>
        ))}
      </div>
      {/* A link out of the dialog (Tokens) closes it, so the page is not left under a modal. */}
      {via === 'cli' ? (
        <div
          onClickCapture={(e) => {
            if ((e.target as HTMLElement).closest('a[href^="/"]')) onOpenChange(false)
          }}
        >
          <CliPanel instance={instance} />
        </div>
      ) : (
      <div
        className="-mx-6 -mt-2 -mb-6 grid min-h-0 md:grid-cols-[240px_minmax(0,1fr)]"
        onClickCapture={(e) => {
          if ((e.target as HTMLElement).closest('a[href^="/"]')) onOpenChange(false)
        }}
      >
        <div role="tablist" aria-label="Your agent" aria-orientation="vertical" className="border-b p-3 md:border-r md:border-b-0">
          {clients.map((c) => (
            <button
              key={c.key}
              type="button"
              role="tab"
              id={`${id}-${c.key}`}
              aria-selected={client === c.key}
              aria-controls={`${id}-panel`}
              onClick={() => setClient(c.key)}
              className={cn(
                'flex w-full items-center gap-3 rounded-md px-3 py-2.5 text-left text-sm font-semibold outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring',
                client === c.key && 'bg-accent-soft text-brand-strong hover:bg-accent-soft',
              )}
            >
              <span aria-hidden="true" className="grid size-8 shrink-0 place-items-center rounded-md border bg-card font-mono text-micro font-bold text-muted-foreground">
                {c.mono}
              </span>
              {c.label}
            </button>
          ))}
        </div>
        <div role="tabpanel" id={`${id}-panel`} aria-labelledby={`${id}-${client}`} className="space-y-4 p-6">
          <Panel client={client} mcp={mcp} />
          <WhenItStops client={client} oauth={mcp.oauth} />
        </div>
      </div>
      )}
    </Dialog>
  )
}
