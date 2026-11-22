import { Plug, Terminal, X } from 'lucide-react'
import { Link } from 'react-router'
import { useMe } from '../../api/queries'
import type { Drop, User } from '../../api/types'
import { useStored } from '../../hooks/useStored'
import { hearsOfComments } from '../../lib/roles'

type State = 'none' | 'connected'

/**
 * AgentHint points the people who can act on a drop's comments at their own agent (design 2026-10-24
 * section 3.6). There is nothing to copy: a connected agent reads the comments itself over MCP, so
 * the hint only says that it can. With no agent connected it offers the Connect dialog; with one
 * connected that has not read comments yet it names the client and what to ask it; once the agent
 * has read comments it is gone for good.
 *
 * It shows only on drops the reader owns or edits, and only while comments are unresolved. Dismissing
 * remembers the state it was dismissed in, per person on this browser, so the hint comes back when
 * that changes: someone who waved away "connect one" still learns what to ask once they have.
 */
export default function AgentHint({ drop, me }: { drop: Drop; me: User }) {
  const full = useMe()
  // Per person: two people who share a browser each dismiss their own hint.
  const [dismissed, setDismissed] = useStored<State | null>(`od.agentHint.${me.id}`, null)
  const agent = full.data?.agent
  if (!hearsOfComments(drop) || drop.social.openChangeRequests === 0 || !agent || agent.hasReadComments) return null
  const state: State = agent.connected ? 'connected' : 'none'
  if (dismissed === state) return null

  const dismiss = (
    <button type="button" aria-label="Dismiss" onClick={() => setDismissed(state)} className="grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-muted focus-ring">
      <X aria-hidden="true" className="size-3.5" />
    </button>
  )
  if (state === 'none') {
    return (
      <div className="flex items-start gap-2.5 rounded-card border border-dashed border-emph-line bg-emph-soft px-3 py-2.5 text-sm">
        <Plug aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-emph" />
        <div className="min-w-0 flex-1">
          <p className="font-semibold">Your agent can fix these for you.</p>
          <p className="text-xs text-muted-foreground">
            Connect dropshelf to Claude Code or another agent once, and it can read and answer comments.{' '}
            <Link to="/connect" className="rounded-sm font-semibold text-brand underline underline-offset-[3px] focus-ring">
              Connect an agent
            </Link>
          </p>
        </div>
        {dismiss}
      </div>
    )
  }
  const client = agent.clientName || 'Your agent'
  return (
    <div className="flex items-center gap-2 text-xs text-muted-foreground">
      <Terminal aria-hidden="true" className="size-3.5 shrink-0 text-emph" />
      <p className="min-w-0 flex-1">
        {client} can read these. Ask it to <em className="text-foreground">fix the comments on {drop.slug}</em>.
      </p>
      {dismiss}
    </div>
  )
}
