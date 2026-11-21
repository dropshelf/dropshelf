import * as RTabs from '@radix-ui/react-tabs'
import { Plug, Zap } from 'lucide-react'
import { useId, useState, type MouseEvent, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useTokens } from '../../api/queries'
import type { Instance, Token } from '../../api/types'
import { useStored, type Codec } from '../../hooks/useStored'
import { relative } from '../../lib/expiry'
import Badge from '../ui/Badge'
import Dialog from '../ui/Dialog'
import { CliTab, ManualTab } from './CliPanel'
import { CommandBox, Note, Row, code, link, select } from './parts'

/** Via is the tab: the CLI through the agent, an MCP client, or the CLI installed by hand. */
type Via = 'cli' | 'mcp' | 'manual'

/** viaCodec reads only the three tabs, so an old or foreign stored value opens on the CLI. */
const viaCodec: Codec<Via> = {
  read: (raw) => (raw === '"cli"' ? 'cli' : raw === '"mcp"' ? 'mcp' : raw === '"manual"' ? 'manual' : undefined),
  write: (v) => JSON.stringify(v),
}

type ClientKey = 'claude' | 'codex-cli' | 'codex-app' | 'other'

const clients: { key: ClientKey; label: string }[] = [
  { key: 'claude', label: 'Claude Code' },
  { key: 'codex-cli', label: 'Codex CLI' },
  { key: 'codex-app', label: 'Codex app' },
  { key: 'other', label: 'Other' },
]

/**
 * McpTab is one MCP client's setup, picked from a dropdown, in the same boxes as the CLI's line. With
 * OAuth the member adds the server and signs in when a browser opens; without it they make a token,
 * and the same commands carry it instead (design 2026-10-03 section 5.13).
 */
function McpTab({ mcp }: { mcp: Instance['mcp'] }) {
  const [client, setClient] = useState<ClientKey>('claude')
  const id = useId()
  const url = mcp.url
  const tokens = (
    <Link to="/connections" className={link}>
      Connections
    </Link>
  )
  let rows: ReactNode
  switch (client) {
    case 'claude':
      rows = mcp.oauth ? (
        <>
          <Row label="Add">
            <CommandBox text={`claude mcp add --transport http -s user dropshelf ${url}`} label="Copy the add command" shell />
          </Row>
          <Row label="Sign in">
            <CommandBox text="claude mcp login dropshelf" label="Copy the sign-in command" shell />
          </Row>
        </>
      ) : (
        <Row label="Add">
          <CommandBox text={`claude mcp add --transport http -s user dropshelf ${url} --header "Authorization: Bearer YOUR_TOKEN"`} label="Copy the add command" shell />
        </Row>
      )
      break
    case 'codex-cli':
      rows = mcp.oauth ? (
        <>
          <Row label="Add">
            <CommandBox text={`codex mcp add dropshelf --url ${url}`} label="Copy the add command" shell />
          </Row>
          <Row label="Sign in">
            <CommandBox text="codex mcp login dropshelf" label="Copy the sign-in command" shell />
          </Row>
        </>
      ) : (
        <>
          <Row label="Add">
            <CommandBox text={`codex mcp add dropshelf --url ${url} --bearer-token-env-var DROPSHELF_TOKEN`} label="Copy the add command" shell />
          </Row>
          <Row>
            <Note>
              Set <code className={code}>DROPSHELF_TOKEN</code> to your token in your shell.
            </Note>
          </Row>
        </>
      )
      break
    case 'codex-app':
      rows = (
        <>
          <Row label="URL">
            <CommandBox text={url} label="Copy the URL" />
          </Row>
          <Row>
            <Note>
              {mcp.oauth ? (
                <>Settings → MCP servers → Add server, name it dropshelf, choose Streamable HTTP, then Authenticate.</>
              ) : (
                <>
                  Settings → MCP servers → Add server, name it dropshelf, choose Streamable HTTP, and set the bearer token variable to <code className={code}>DROPSHELF_TOKEN</code>.
                </>
              )}
            </Note>
          </Row>
        </>
      )
      break
    case 'other':
      rows = (
        <>
          <Row label="URL">
            <CommandBox text={url} label="Copy the URL" />
          </Row>
          <Row>
            <Note>
              {mcp.oauth ? 'Streamable HTTP. Sign in with OAuth, or send a token from ' : 'Streamable HTTP, with a token from '}
              {tokens} as <code className={code}>Authorization: Bearer</code>.
            </Note>
          </Row>
        </>
      )
      break
  }
  return (
    <div className="space-y-2.5">
      {!mcp.oauth && <p className="text-label text-muted-foreground">Create a token on {tokens} first.</p>}
      <Row label="Client">
        <select id={`${id}-client`} aria-label="Your client" value={client} onChange={(e) => setClient(e.target.value as ClientKey)} className={select}>
          {clients.map((c) => (
            <option key={c.key} value={c.key}>
              {c.label}
            </option>
          ))}
        </select>
      </Row>
      {rows}
    </div>
  )
}

/**
 * SignIns is the dialog's foot: each app signed in from (an MCP client or the CLI) and when it was
 * last used, which is honest where a "connected" dot is not: a sign-in lasts until 30 idle days
 * pass, whether or not anything still uses it. Manage opens Tokens, where each can be signed out.
 * The dialog shows no foot until something has signed in.
 */
function SignIns({ signIns }: { signIns: Token[] }) {
  const now = new Date()
  return (
    <div className="flex w-full min-w-0 items-center gap-3 text-label">
      <ul aria-label="Signed in" className="flex min-w-0 flex-1 flex-wrap gap-x-3 gap-y-1">
        {signIns.slice(0, 2).map((t) => (
          <li key={t.id} className="min-w-0 truncate">
            <span className="font-semibold">{t.oauth!.client}</span>{' '}
            <span className="text-muted-foreground">· {t.lastUsedAt ? `active ${relative(now, new Date(t.lastUsedAt))}` : 'not used yet'}</span>
          </li>
        ))}
        {signIns.length > 2 && <li className="text-muted-foreground">and {signIns.length - 2} more</li>}
      </ul>
      <Link to="/connections" className={link}>
        Manage
      </Link>
    </div>
  )
}

const tab =
  'inline-flex h-8 min-w-0 flex-1 cursor-pointer items-center justify-center gap-1.5 rounded-inner px-2.5 text-label font-semibold whitespace-nowrap text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-[state=active]:bg-card data-[state=active]:text-foreground data-[state=active]:shadow-sm dark:data-[state=active]:bg-pressed'

/**
 * ConnectDialog is "Connect your agent" behind the AI ring (design components/sidebar.md, Connect;
 * explorations/connect-dialog-explorations.html, B): three tabs in a segmented control, the CLI first
 * and marked Fastest, then MCP and the CLI installed by hand, each a few labelled boxes to copy with
 * this instance's address already in them. The chosen tab is remembered.
 */
export default function ConnectDialog({ open, onOpenChange, instance }: { open: boolean; onOpenChange: (o: boolean) => void; instance: Instance }) {
  const [via, setVia] = useStored<Via>('od.connect.via', 'cli', viaCodec)
  const tokens = useTokens()
  const signIns = (tokens.data?.items ?? []).filter((t) => t.oauth).sort((a, b) => (b.lastUsedAt ?? '').localeCompare(a.lastUsedAt ?? ''))
  // A link out of the dialog (Tokens, Manage) closes it, so the page is not left under a modal.
  const leave = (e: MouseEvent) => {
    if ((e.target as HTMLElement).closest('a[href^="/"]')) onOpenChange(false)
  }
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      size="wide"
      icon={<Plug />}
      title="Connect your agent"
      description="Your coding agent can deploy and share drops for you."
      footer={
        signIns.length > 0 && (
          <div className="w-full min-w-0" onClickCapture={leave}>
            <SignIns signIns={signIns} />
          </div>
        )
      }
    >
      <RTabs.Root value={via} onValueChange={(v) => setVia(v as Via)} onClickCapture={leave} className="space-y-4">
        <RTabs.List aria-label="How your agent connects" className="flex gap-0.5 rounded-md border bg-muted p-0.5">
          <RTabs.Trigger value="cli" aria-label="CLI, Fastest" className={tab}>
            CLI
            <Badge tone="success" icon={<Zap />} className="h-[18px] px-1.5 text-micro">
              Fastest
            </Badge>
          </RTabs.Trigger>
          <RTabs.Trigger value="mcp" className={tab}>
            MCP
          </RTabs.Trigger>
          <RTabs.Trigger value="manual" className={tab}>
            CLI <span className="font-medium text-muted-foreground">(manual)</span>
          </RTabs.Trigger>
        </RTabs.List>
        <RTabs.Content value="cli" className="outline-none">
          <CliTab instance={instance} />
        </RTabs.Content>
        <RTabs.Content value="mcp" className="outline-none">
          <McpTab mcp={instance.mcp} />
        </RTabs.Content>
        <RTabs.Content value="manual" className="outline-none">
          <ManualTab instance={instance} />
        </RTabs.Content>
      </RTabs.Root>
    </Dialog>
  )
}
