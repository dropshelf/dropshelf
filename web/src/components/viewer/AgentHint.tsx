import { Sparkles, X } from 'lucide-react'
import { Link } from 'react-router'
import { useOpenConnect } from '../connect/openConnect'
import { useMe } from '../../api/queries'
import type { Drop, User } from '../../api/types'
import { useStored } from '../../hooks/useStored'
import { hearsOfComments } from '../../lib/roles'
import Tooltip from '../ui/Tooltip'

type State = 'none' | 'connected'

const link = 'rounded-sm font-medium text-ai underline underline-offset-[3px] focus-ring'

/**
 * AgentHint points the people who can act on a drop's comments at their own agent (design 2026-10-24
 * section 3.6). There is nothing to copy: a connected agent reads the comments itself over MCP, so
 * the hint only says that it can, counting the change requests ("this change request and fix it",
 * "these 3 change requests and fix them"). With no agent connected it offers the Connect dialog; with
 * one connected that has not read comments yet it names the client and what to ask it; once the agent
 * has read comments it is gone for good.
 *
 * It shows only on drops the reader owns or edits, and only while comments are unresolved. Dismissing
 * remembers the state it was dismissed in, per person on this browser, so the hint comes back when
 * that changes: someone who waved away "connect one" still learns what to ask once they have.
 */
export default function AgentHint({ drop, me }: { drop: Drop; me: User }) {
  const full = useMe()
  const openConnect = useOpenConnect()
  // Per person: two people who share a browser each dismiss their own hint.
  const [dismissed, setDismissed] = useStored<State | null>(`od.agentHint.${me.id}`, null)
  const agent = full.data?.agent
  if (!hearsOfComments(drop) || drop.social.openChangeRequests === 0 || !agent || agent.hasReadComments) return null
  const state: State = agent.connected ? 'connected' : 'none'
  if (dismissed === state) return null

  const n = drop.social.openChangeRequests
  // Right for one as well as several (design session 2026-11-22).
  const what = n === 1 ? 'this change request and fix it' : `these ${n} change requests and fix them`

  return (
    // A soft iris callout with no border (design-system.html, Callouts): iris because it is about an agent.
    <div className="grid grid-cols-[28px_1fr_auto] gap-2.5 rounded-card bg-ai-soft py-2.5 pr-2 pl-2.5 text-label">
      <span aria-hidden="true" className="grid size-7 place-items-center rounded-md bg-surface text-ai shadow-e1">
        <Sparkles className="size-[15px]" />
      </span>
      {state === 'none' ? (
        <div className="min-w-0 self-center">
          <p>Your agent can read {what}.</p>
          <p className="mt-0.5 text-xs text-text-muted">
            Connect dropshelf to Claude Code or another agent once, and it can read and answer comments.{' '}
            {/* The dialog opens over this drop; outside the shell the address does the same over Home. */}
            {openConnect ? (
              <button type="button" onClick={openConnect} aria-haspopup="dialog" className={link}>
                Connect an agent
              </button>
            ) : (
              <Link to="/connect" className={link}>
                Connect an agent
              </Link>
            )}
          </p>
        </div>
      ) : (
        <div className="min-w-0 self-center">
          <p>
            {agent.clientName || 'Your agent'} can read {what}. Ask it:
          </p>
          <q className="mt-1 block font-mono text-xs text-ai [quotes:none]">Fix the comments on {drop.slug}</q>
        </div>
      )}
      <Tooltip label="Dismiss">
        <button type="button" aria-label="Dismiss" onClick={() => setDismissed(state)} className="grid size-7 place-items-center rounded-md text-text-muted hover:bg-hover hover:text-text focus-ring">
          <X aria-hidden="true" className="size-3.5" />
        </button>
      </Tooltip>
    </div>
  )
}
