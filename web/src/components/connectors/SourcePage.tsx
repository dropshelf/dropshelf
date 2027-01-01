import { ArrowLeft, Ban, Box, RefreshCw, Trash2 } from 'lucide-react'
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { detailOf } from '../../api/client'
import { connectorKeys, useDeleteSource, useQueryApprovals, useRecheck, useSources } from '../../api/connectors'
import type { ConnectorSource } from '../../api/types'
import { configOf, driverName, httpConfigOf, httpSignInWord, kindWord, listWords, mcpConfigOf, pointsTo, signInWord, sourceKind, sourcePath, type SourceKind } from '../../lib/connectors'
import { Notice } from '../admin/bits'
import Button from '../ui/Button'
import Dialog from '../ui/Dialog'
import * as Tabs from '../ui/Tabs'
import { EmptyState, KindTile, LoadFailed, SkeletonRows, backLink } from './bits'
import DatabaseEditor from './DatabaseForm'
import GrantsTab from './GrantsTab'
import HttpEditor from './HttpEditor'
import { impactSentence } from './impact'
import McpEditor from './McpEditor'
import MembersTab from './MembersTab'
import QueriesTab from './QueriesTab'

const words: Record<string, string> = { grants: 'Grants', queries: 'Queries', connection: 'Connection', limits: 'Limits', tools: 'Tools', members: 'Members' }

/** tabsOf is the tabs a source's kind has. A tab that does not apply is absent: no grants or limits on an MCP server, no members where nobody signs in. */
function tabsOf(source: ConnectorSource): string[] {
  const kind = sourceKind(source)
  switch (kind) {
    case 'sql':
    case 'documents':
    case 'http':
      return ['grants', 'queries', 'connection', 'limits']
    case 'mcp':
      return mcpConfigOf(source).auth === 'none' ? ['tools', 'queries', 'connection'] : ['tools', 'members', 'queries', 'connection']
    case 'other':
      // A kind the app does not know has nothing here it could show or save.
      return []
    default:
      // A kind added to SourceKind has to say here which tabs it has.
      return kind satisfies never
  }
}

/** editorOf is which editor a kind's source opens in: none for a kind the app does not know. */
function editorOf(kind: SourceKind): 'database' | 'mcp' | 'http' | 'none' {
  switch (kind) {
    case 'sql':
    case 'documents':
      return 'database'
    case 'mcp':
      return 'mcp'
    case 'http':
      return 'http'
    case 'other':
      return 'none'
    default:
      return kind satisfies never
  }
}

/**
 * SourcePage is one source as a page, at /admin/connectors/sources/{name}/{tab}: a way back to
 * Sources, the kind's icon and word, the name, where it points, its two actions and the tabs of its
 * kind. A grant and a query open as windows over it, and closing one returns here. It waits for the
 * sources list to name the source, so opened by its address it says it is loading, and a source
 * deleted meanwhile says so.
 */
export default function SourcePage({ name, tab }: { name: string; tab?: string }) {
  const sources = useSources()
  const source = sources.data?.find((s) => s.name === name)
  if (source) return <Opened key={source.id} source={source} tab={tab} all={sources.data ?? []} />
  return (
    <div className="space-y-4">
      <Link to="/admin/connectors" className={backLink}>
        <ArrowLeft aria-hidden="true" />
        Sources
      </Link>
      {sources.isPending && <SkeletonRows label="Loading the source" rows={3} />}
      {sources.isError && <LoadFailed what="The source could not be loaded." detail={detailOf(sources.error)} onRetry={() => void sources.refetch()} />}
      {sources.data && <p className="text-sm">That source is no longer here.</p>}
    </div>
  )
}

function Opened({ source, tab, all }: { source: ConnectorSource; tab?: string; all: ConnectorSource[] }) {
  const navigate = useNavigate()
  const location = useLocation()
  const recheck = useRecheck()
  const added = (location.state as { added?: string } | null)?.added
  // n counts the saves: a second save says the same "Saved.", and the new key shows its toast again.
  const [said, setSaid] = useState<{ text?: string; alert?: string; n?: number }>(added ? { text: `${added} was added.` } : {})
  const qc = useQueryClient()
  // The editor starts from what was saved when it was last opened, saved or discarded: a read behind
  // the admin's back never replaces what they are typing. A save or Discard starts it again.
  const [base, setBase] = useState({ source, round: 0 })
  const restart = (from: ConnectorSource) => setBase((b) => ({ source: from, round: b.round + 1 }))
  const [unsaved, setUnsaved] = useState<string[]>([])
  const [leaving, setLeaving] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const mcp = sourceKind(source) === 'mcp'
  const api = sourceKind(source) === 'http'
  const other = sourceKind(source) === 'other'
  const editor = editorOf(sourceKind(source))
  const tabs = tabsOf(source)
  const current = tab && tabs.includes(tab) ? tab : tabs[0]

  // Closing the browser's tab with unsaved changes asks, as leaving through the page does.
  const dirty = unsaved.length > 0
  useEffect(() => {
    if (!dirty) return
    const ask = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', ask)
    return () => window.removeEventListener('beforeunload', ask)
  }, [dirty])

  function saved(note?: string) {
    setSaid((p) => ({ text: note ? `Saved. ${note}` : 'Saved.', n: (p.n ?? 0) + 1 }))
    setUnsaved([])
    // The sources were read again before the save answered, so the cache holds what was saved.
    restart(qc.getQueryData<ConnectorSource[]>(connectorKeys.sources)?.find((s) => s.id === source.id) ?? source)
  }

  function checkAgain() {
    setSaid({})
    recheck.mutate(source.id, {
      onSuccess: (r) => setSaid(r.recheckError ? { alert: r.recheckError } : { text: `Checked again. ${impactSentence(r.impact, 'checked')}` }),
      onError: (e) => setSaid({ alert: `Checking again failed. ${detailOf(e)}` }),
    })
  }

  return (
    <div className="space-y-4">
      <Link
        to="/admin/connectors"
        className={backLink}
        onClick={(e) => {
          if (!dirty) return
          e.preventDefault()
          setLeaving(true)
        }}
      >
        <ArrowLeft aria-hidden="true" />
        Sources
      </Link>
      <div className="flex flex-wrap items-center gap-3">
        <KindTile kind={source.kind} size="lg" />
        <div className="min-w-0 flex-1 basis-60">
          <p className="text-xs text-text-muted">{kindWord(source.kind)}</p>
          <h3 className="font-mono text-xl leading-7 font-semibold tracking-[-0.01em] break-all">{source.name}</h3>
          {!other && <p className="text-label break-all text-text-muted">{`${mcp ? signInWord(mcpConfigOf(source).auth) : api ? httpSignInWord(httpConfigOf(source).auth) : driverName(source.driver)} · ${pointsTo(source.driver, configOf(source))}`}</p>}
        </div>
        <div className="flex flex-wrap gap-2">
          {/* Nothing here can check the queries of a kind this version does not know. */}
          {!other && (
            <Button variant="secondary" aria-label={`Check the queries on ${source.name} again`} loading={recheck.isPending} onClick={checkAgain}>
              <RefreshCw aria-hidden="true" />
              Check again
            </Button>
          )}
          <Button variant="danger" onClick={() => setDeleting(true)}>
            <Trash2 aria-hidden="true" />
            Delete source…
          </Button>
        </div>
      </div>
      <Notice key={said.n} text={said.text} alert={said.alert} />
      {other && <EmptyState icon={<Box aria-hidden="true" />} title="Nothing to set here" help="This version of dropshelf does not know this kind of source. Another version added it." />}
      {!other && (
        <Tabs.Root value={current} onValueChange={(v) => navigate(sourcePath(source.name, v))}>
          <Tabs.List aria-label={source.name}>
            {tabs.map((t) => (
              <Tabs.Trigger key={t} value={t} className="shrink-0">
                {words[t]}
              </Tabs.Trigger>
            ))}
          </Tabs.List>
          <Tabs.Content value={current} className="pt-5 outline-none">
            {current === 'grants' && <GrantsTab fixed={source.name} />}
            {current === 'queries' && <QueriesTab fixed={source.name} />}
            {current === 'members' && <MembersTab source={source} />}
            {editor === 'mcp' && <McpEditor key={base.round} source={base.source} tab={current} onSaved={saved} />}
            {editor === 'http' && (
              <HttpEditor
                key={base.round}
                source={base.source}
                tab={current}
                onSaved={saved}
                onDirty={setUnsaved}
                onDiscard={() => {
                  setUnsaved([])
                  restart(source)
                }}
              />
            )}
            {editor === 'database' && (
              <DatabaseEditor
                key={base.round}
                source={base.source}
                tab={current}
                onSaved={saved}
                onDirty={setUnsaved}
                onDiscard={() => {
                  setUnsaved([])
                  restart(source)
                }}
              />
            )}
          </Tabs.Content>
        </Tabs.Root>
      )}
      {leaving && (
        <Dialog
          open
          onOpenChange={(o) => !o && setLeaving(false)}
          title="Leave without saving?"
          description={`Changes to ${listWords(unsaved)} are not saved.`}
          footer={
            <>
              <Button variant="secondary" onClick={() => navigate('/admin/connectors')}>
                Leave without saving
              </Button>
              <Button onClick={() => setLeaving(false)}>Keep editing</Button>
            </>
          }
        >
          {null}
        </Dialog>
      )}
      {deleting && <DeleteSource source={source} all={all} onClose={() => setDeleting(false)} />}
    </div>
  )
}

/**
 * DeleteSource asks once before a source goes. A source kept versions of drops still read is refused
 * before anything is asked, and names those drops. Afterwards the reader is back on Sources, which
 * says what was deleted, with the focus on the source that followed it.
 */
function DeleteSource({ source, all, onClose }: { source: ConnectorSource; all: ConnectorSource[]; onClose: () => void }) {
  const navigate = useNavigate()
  const remove = useDeleteSource()
  const inUse = (source.usage?.drops ?? 0) > 0
  // The drops that read it, for the refusal: those its queries are in.
  const readers = useQueryApprovals({ source: source.id }, inUse)
  const slugs = [...new Set((readers.data?.pages.flatMap((p) => p.items) ?? []).map((q) => q.drop.slug))].sort()
  const names = all.map((s) => s.name).sort()
  const i = names.indexOf(source.name)
  const next = names[i + 1] ?? names[i - 1]

  if (inUse) {
    return (
      <Dialog
        open
        onOpenChange={(o) => !o && onClose()}
        icon={<Ban aria-hidden="true" />}
        title={`${source.name} is still in use`}
        description="Kept versions of these drops read it. Delete those versions or drops first."
        footer={
          <Button variant="secondary" onClick={onClose}>
            Close
          </Button>
        }
      >
        {slugs.length > 0 && (
          <ul aria-label="Drops that read it" className="max-h-48 overflow-auto font-mono text-label">
            {slugs.slice(0, 8).map((d) => (
              <li key={d}>{d}</li>
            ))}
            {slugs.length > 8 && <li className="font-sans text-text-muted">and {slugs.length - 8} more</li>}
          </ul>
        )}
      </Dialog>
    )
  }
  return (
    <Dialog
      open
      onOpenChange={(o) => !o && onClose()}
      icon={<Trash2 aria-hidden="true" />}
      title={`Delete ${source.name}?`}
      description={
        sourceKind(source) === 'mcp'
          ? "Every member's connection to it goes too. This cannot be undone."
          : sourceKind(source) === 'other'
            ? 'This cannot be undone.'
            : source.secret
              ? 'Its credential and grants go with it. This cannot be undone.'
              : 'Its grants go with it. This cannot be undone.'
      }
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="danger" loading={remove.isPending} onClick={() => remove.mutate(source.id, { onSuccess: () => navigate('/admin/connectors', { state: { deleted: source.name, next } }) })}>
            Delete source
          </Button>
        </>
      }
    >
      {remove.error && (
        <p role="alert" className="text-sm text-danger">
          {detailOf(remove.error)}
        </p>
      )}
    </Dialog>
  )
}
