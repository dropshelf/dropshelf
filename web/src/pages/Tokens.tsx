import { Check, KeyRound, Plug, Plus, RefreshCw, CircleAlert } from 'lucide-react'
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode, type RefObject } from 'react'
import { Link } from 'react-router'
import { ApiError, detailOf } from '../api/client'
import { useCreateToken, useInstance, useRevokeToken, useTokens } from '../api/queries'
import type { Instance, NewToken, Token } from '../api/types'
import ExpiryMark from '../components/ExpiryMark'
import Button from '../components/ui/Button'
import { buttonClass } from '../components/ui/buttonClass'
import { cn } from '../components/ui/cn'
import CopyButton from '../components/ui/CopyButton'
import Dialog from '../components/ui/Dialog'
import EmptyState from '../components/ui/EmptyState'
import { Input } from '../components/ui/Input'
import { expiryOf, relative } from '../lib/expiry'
import { dateFormat, lifetimeLabel, msOf } from '../lib/retention'

// The lifetimes worth offering. They are a starting point rather than a rule: the instance's ceiling
// clips them and the instance's own default joins them, in lifetimes() below.
const choices = ['7d', '30d', '90d', '365d']

/**
 * lifetimes are the expiry choices this instance will actually honour. The server caps a longer
 * expiresIn silently and answers with the shorter expiresAt, so a choice above maxTTL is not an
 * error the reader can learn from: it is a token that expires sooner than the one they asked for,
 * with nothing on screen having said so. Clipping the list is what stands between them and that.
 *
 * Every lifetime here goes through msOf, because a token TTL is not held to the whole days retention
 * is: internal/config asks only that these two are positive and that the default is not above the
 * ceiling, so a ceiling of 732h and a default of 12h both reach this page as Go durations. Read as
 * milliseconds they compare with the four choices like anything else, which is why a ceiling in
 * hours still offers the whole-day choices under it and a sub-day default sorts first.
 *
 * Two rules follow. An instance whose ceiling is under every choice still has to offer something,
 * and the one lifetime it certainly honours is the ceiling itself. And the instance's own default is
 * always in the list, because the tiles start on it: a default matching no tile is a control that
 * shows no lifetime and submits one, which is the mismatch the retention selector already spent a
 * round closing. The server refuses a config whose defaultTTL is above its maxTTL, so adding the
 * default cannot widen the ceiling.
 */
function lifetimes(rules: Instance['tokens']): string[] {
  const max = msOf(rules.maxTTL)
  const under = choices.filter((c) => msOf(c) <= max)
  const offered = under.length > 0 ? under : [rules.maxTTL]
  if (!offered.includes(rules.defaultTTL)) offered.push(rules.defaultTTL)
  // In order of length. A lifetime msOf cannot read makes this comparator answer NaN, which sort
  // treats as a tie rather than as an ordering, so such a value keeps its insertion position
  // instead of sorting anywhere in particular. That is a statement about what would happen and
  // not about what does: the only two values that reach here are the instance's ceiling and its
  // default, and the parser reads every shape internal/config can emit for either, so a conforming
  // server cannot produce one. If that ever stops being true, the fix is a total ordering here and
  // not a comment.
  return offered.sort((a, b) => msOf(a) - msOf(b))
}

// A row says the day and not the minute (design/components/tokens.md, Words). The new token's own
// expiry keeps dateFormat's time, because that one is the date the server granted.
const dayFormat = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })
const day = (iso: string) => dayFormat.format(new Date(iso))

// The drop viewer's Online availability tiles (RetentionSelector's tile): 40px, an 8px radius, muted
// text; the chosen length takes the brand border, doubled with an inset ring, the soft fill and
// semibold brand text. The radio inside is sr-only, so the focus ring is drawn from its focus.
const tile =
  'flex h-10 cursor-pointer items-center justify-center rounded-md border border-input bg-card px-1.5 text-sm whitespace-nowrap text-muted-foreground transition-colors duration-[120ms] hover:border-input-hover hover:text-foreground has-[:checked]:border-brand has-[:checked]:bg-accent-soft has-[:checked]:font-semibold has-[:checked]:text-brand has-[:checked]:ring-1 has-[:checked]:ring-brand has-[:checked]:ring-inset has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-ring motion-reduce:transition-none'

// The create panel rises 6px into place over 220ms as it opens, as Profile's parts do on arrival.
// Nothing moves with reduced motion.
const rise = 'animate-in fade-in slide-in-from-bottom-1.5 fill-mode-both duration-[220ms] ease-[cubic-bezier(.2,.8,.2,1)] motion-reduce:animate-none'

// Under 640px of page the columns fold into line 3 of the name cell and the row's button stays at
// its right, so a phone never scrolls a table sideways (the drop list's rows do the same at 720px).
const wide = '@max-[639px]:hidden'
const narrow = 'hidden @max-[639px]:flex'
const sub = 'mt-0.5 flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted-foreground'
const dot = <span aria-hidden="true">·</span>

/** Where the focus goes after a revoke: the row now at the revoked row's place in the same list. */
type After = { id: string; app: boolean; index: number }

/**
 * Tokens is the personal access token screen (design/components/tokens.md): the tokens a member made
 * and the apps an agent signed in from, as two lists of two-line rows split on oauth, a token created
 * on demand with a lifetime the instance allows, and the plaintext copied in the one moment it
 * exists.
 *
 * A token is the only credential this dashboard ever shows the reader, so three things are
 * deliberate. The plaintext is on screen once and there is no second chance to read it, which is the
 * server's behaviour and not a limitation of this page; Copy token is the primary button and Done
 * asks once when nothing was copied. Screen readers hear that the token exists and must be copied,
 * never the secret itself. And every row says when its token expires in words rather than only as a
 * date, so a credential that stopped working last month does not read as one that is still live.
 */
export default function Tokens() {
  const instance = useInstance()
  const tokens = useTokens()
  const create = useCreateToken()
  const revoke = useRevokeToken()
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const [nameMissing, setNameMissing] = useState(false)
  const [expiresIn, setExpiresIn] = useState<string | null>(null)
  const [fresh, setFresh] = useState<NewToken | null>(null)
  const [copied, setCopied] = useState(false)
  const [guard, setGuard] = useState(false)
  const [said, setSaid] = useState('')
  const [notice, setNotice] = useState('')
  const [revoking, setRevoking] = useState<Token | null>(null)
  const ids = { name: useId(), nameHint: useId(), nameError: useId(), when: useId(), ceiling: useId(), tokens: useId(), apps: useId(), panel: useId(), fresh: useId() }

  // The heading is on screen in every state this page has and names what the reader was working on,
  // so it is the focus target when nothing better survives. tabIndex -1 makes it focusable to script
  // without putting a heading into the Tab order.
  const heading = useRef<HTMLHeadingElement>(null)
  const createButton = useRef<HTMLButtonElement>(null)
  const nameInput = useRef<HTMLInputElement>(null)
  const copyButton = useRef<HTMLButtonElement>(null)
  const guardCancel = useRef<HTMLButtonElement>(null)
  const rowButtons = useRef(new Map<string, HTMLButtonElement>())
  const revokeFallback = useRef<HTMLElement | null>(null)

  // A control that the next render puts on screen, to be focused once it is there: the panel's Name
  // when it opens, Copy token when the token arrives, Create token when either closes.
  const pendingFocus = useRef<RefObject<HTMLElement | null> | null>(null)
  // The revoked row, until the list without it is on screen.
  const after = useRef<After | null>(null)

  const items = tokens.data?.items
  // Both run after every render, because what they wait for arrives with a render of its own: the
  // panel or the new token mounting, and the list coming back without the revoked row. A revoke's
  // hook refetches before the dialog closes, but the commit with the new rows can still come later.
  useEffect(() => {
    const target = pendingFocus.current
    if (!target) return
    pendingFocus.current = null
    ;(target.current ?? heading.current)?.focus()
  })
  useEffect(() => {
    const gone = after.current
    if (!gone || !items || items.some((t) => t.id === gone.id)) return
    after.current = null
    const list = items.filter((t) => Boolean(t.oauth) === gone.app)
    const next = list[Math.min(gone.index, list.length - 1)]
    const target = (next && rowButtons.current.get(next.id)) || heading.current
    // The dialog restores the focus when it finishes closing, and its opener went with the row, so
    // it falls back to this. Focusing now as well covers a dialog that has already closed.
    revokeFallback.current = target
    target?.focus()
  })

  const rules = instance.data?.tokens
  const options = rules ? lifetimes(rules) : []
  const selected = expiresIn ?? rules?.defaultTTL ?? ''
  const now = new Date()
  const personal = items?.filter((t) => !t.oauth) ?? []
  const apps = items?.filter((t) => t.oauth) ?? []
  const ready = tokens.data !== undefined
  // The form's bounds are the instance's, so nothing offers to create a token before they arrive.
  // Opening a form against a guessed default would offer a lifetime this instance may cap without a
  // word.
  const canCreate = rules !== undefined
  const empty = ready && personal.length === 0 && !open && !fresh
  const taken = name.trim() !== '' && personal.find((t) => t.name.toLowerCase() === name.trim().toLowerCase())

  function openPanel() {
    setOpen(true)
    setNotice('')
    pendingFocus.current = nameInput
  }

  function closePanel() {
    setOpen(false)
    setName('')
    setNameMissing(false)
    setExpiresIn(null)
    create.reset()
    pendingFocus.current = createButton
  }

  function submit(e: FormEvent) {
    e.preventDefault()
    const trimmed = name.trim()
    // Create token is never disabled for an empty name: a button that does nothing explains nothing.
    if (trimmed === '') {
      setNameMissing(true)
      nameInput.current?.focus()
      return
    }
    create.mutate(
      { name: trimmed, expiresIn: selected },
      {
        onSuccess: (t) => {
          setFresh(t)
          setCopied(false)
          setGuard(false)
          setOpen(false)
          setName('')
          setExpiresIn(null)
          setNotice('')
          // The moment, not the secret: the sentence is what a screen reader hears, and the focus on
          // Copy token is what they do next. The plaintext is there to read, not read out.
          setSaid(`Token ${t.name} created. It is shown once, so copy it now.`)
          pendingFocus.current = copyButton
        },
      },
    )
  }

  // Shown once means kept nowhere after: the page's copy goes, and the mutation's answer, which holds
  // the same plaintext, is reset so the cache lets go of it too.
  function closeFresh() {
    setFresh(null)
    create.reset()
    setGuard(false)
    setSaid('')
    pendingFocus.current = createButton
  }

  function done() {
    if (copied) {
      closeFresh()
      return
    }
    // Once, in place, never a second dialog: the token is still on screen beside the question.
    setGuard(true)
    pendingFocus.current = guardCancel
  }

  // One close for Cancel, for Escape and for a revoke that worked, so a refusal cannot follow the
  // dialog to the next token: Cancel is a button and does not go through onOpenChange, so a reset
  // written there alone would leave the last error under the dialog the reader opens next.
  function closeRevoke() {
    revoke.reset()
    setRevoking(null)
  }

  function startRevoke(t: Token) {
    revokeFallback.current = heading.current
    setRevoking(t)
  }

  function confirmRevoke(t: Token) {
    const app = Boolean(t.oauth)
    const label = t.oauth?.client ?? t.name
    const list = (items ?? []).filter((x) => Boolean(x.oauth) === app)
    const ended = (already: boolean) => {
      after.current = { id: t.id, app, index: list.findIndex((x) => x.id === t.id) }
      if (fresh?.id === t.id) closeFresh()
      setNotice(`${label} was ${already ? 'already ' : ''}${app ? 'signed out' : 'revoked'}.`)
      closeRevoke()
    }
    revoke.mutate(t.id, {
      onSuccess: () => ended(false),
      onError: (err) => {
        // Already gone is the goal met, not an error. The list is read again so the row goes too.
        if (err instanceof ApiError && err.status === 404) {
          void tokens.refetch()
          ended(true)
        }
      },
    })
  }

  const createAction = (
    <Button ref={createButton} onClick={openPanel}>
      <Plus aria-hidden="true" />
      Create token
    </Button>
  )

  return (
    <div>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-[1_1_320px]">
          <h1 ref={heading} tabIndex={-1} className="text-2xl leading-8 font-semibold outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
            Tokens
          </h1>
          <p className="mt-1 max-w-[68ch] text-sm text-muted-foreground">
            Tokens let scripts, CI and agents use Dropshelf as you. Send one as <code className="font-mono text-xs text-foreground">Authorization: Bearer</code>.
          </p>
        </div>
        {canCreate && ready && personal.length > 0 && !open && !fresh && createAction}
      </div>

      {instance.data && <ConnectLine oauth={instance.data.mcp.oauth} />}

      {/* Always in the page, empty or not: a live region has to be there before its content changes
          or the change is never announced. */}
      <p role="status" className="sr-only">
        {said}
      </p>
      <p role="status" className={cn('text-sm text-muted-foreground', notice && 'mt-6')}>
        {notice}
      </p>

      {tokens.isPending && <Skeleton />}
      {/* The read has retries off, so the reason is on screen at once and asking again is the
          reader's own move rather than something they wait behind. */}
      {tokens.isError && (
        <div className="mt-10 flex flex-col items-start gap-3 rounded-card border border-danger-line bg-danger-soft p-4">
          <p role="alert" className="text-sm text-danger">
            <b className="font-semibold">The tokens could not be loaded.</b> {detailOf(tokens.error)}
          </p>
          <Button variant="outline" onClick={() => void tokens.refetch()}>
            <RefreshCw aria-hidden="true" />
            Try again
          </Button>
        </div>
      )}

      {ready && (
        <section aria-labelledby={ids.tokens} className="mt-10">
          <SectionHead id={ids.tokens} title="Personal access tokens" line="For scripts, CI and anything that can't sign in." />

          {open && rules && (
            <form onSubmit={submit} noValidate aria-labelledby={ids.panel} className={cn('@container mb-4 grid gap-5 rounded-card border bg-card p-5 shadow-sm', rise)}>
              <h3 id={ids.panel} className="text-base font-semibold">
                New token
              </h3>
              <div className="max-w-[360px] min-w-0">
                <label htmlFor={ids.name} className="mb-1 block text-sm font-medium">
                  Name
                </label>
                {/* maxLength counts UTF-16 code units and the server counts 64 runes, so this is a
                    soft guard for the ordinary case and the server has the last word: its 400 is
                    what the reader sees for a name this attribute let through. */}
                <Input
                  ref={nameInput}
                  id={ids.name}
                  value={name}
                  onChange={(e) => {
                    setName(e.target.value)
                    setNameMissing(false)
                  }}
                  maxLength={64}
                  autoComplete="off"
                  placeholder="ci, laptop, release-bot"
                  invalid={nameMissing}
                  aria-describedby={nameMissing ? `${ids.nameError} ${ids.nameHint}` : ids.nameHint}
                  className="w-full"
                />
                {nameMissing && (
                  <p id={ids.nameError} className="mt-1 text-xs text-danger">
                    Give the token a name, such as ci or laptop.
                  </p>
                )}
                {/* Names need not be unique, so one already in use is a hint and not a refusal. */}
                <p id={ids.nameHint} className="mt-1 text-xs text-muted-foreground">
                  {taken ? `You already have a token called ${taken.name}. A different name helps tell them apart.` : 'What uses it, so you can tell tokens apart later.'}
                </p>
              </div>
              <fieldset aria-describedby={`${ids.when} ${ids.ceiling}`} className="min-w-0">
                <legend className="mb-1 text-sm font-medium">Expires in</legend>
                <div className="grid max-w-[520px] grid-cols-4 gap-2 @max-[420px]:grid-cols-2">
                  {options.map((c) => (
                    <label key={c} className={tile}>
                      <input type="radio" name={`${ids.panel}-ttl`} value={c} checked={selected === c} onChange={() => setExpiresIn(c)} className="sr-only" />
                      {lifetimeLabel(c)}
                    </label>
                  ))}
                </div>
                {/* Always rendered: a live region has to be in the page before its text changes. */}
                <p id={ids.when} aria-live="polite" className="mt-2">
                  <span className="inline-flex rounded-full border border-accent-line bg-accent-soft px-3 py-1.5 text-sm font-semibold text-brand">{`Expires ${dayFormat.format(new Date(now.getTime() + msOf(selected)))}`}</span>
                </p>
                <p id={ids.ceiling} className="mt-1 text-xs text-muted-foreground">
                  {`Every token expires. This instance allows up to ${lifetimeLabel(rules.maxTTL)}.`}
                </p>
              </fieldset>
              {create.isError && (
                <p role="alert" className="flex items-start gap-2 rounded-card border border-danger-line bg-danger-soft px-3 py-2.5 text-sm text-danger">
                  <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
                  {`The token was not created. ${detailOf(create.error)}`}
                </p>
              )}
              <div className="flex flex-wrap justify-end gap-2">
                <Button variant="outline" onClick={closePanel}>
                  Cancel
                </Button>
                <Button type="submit" loading={create.isPending}>
                  Create token
                </Button>
              </div>
            </form>
          )}

          {fresh && (
            <div aria-labelledby={ids.fresh} className="mb-4 grid gap-4 rounded-card border border-success-line bg-success-soft p-5">
              <div className="flex items-start gap-3">
                <span aria-hidden="true" className="grid size-8 shrink-0 place-items-center rounded-full border border-success-line bg-card text-success">
                  <Check className="size-4" />
                </span>
                <div className="min-w-0">
                  <h3 id={ids.fresh} className="text-base font-semibold break-words">{`Token ${fresh.name} created`}</h3>
                  <p className="mt-0.5 text-sm text-muted-foreground">Copy this token now. Dropshelf can't show it again.</p>
                </div>
              </div>
              <div className="flex flex-wrap items-stretch gap-2">
                <code role="group" aria-label={`New token ${fresh.name}, shown once`} className="flex min-h-9 min-w-0 flex-[1_1_300px] items-center rounded-md bg-code px-3 py-2 font-mono text-label break-all text-code-fg">
                  {fresh.token}
                </code>
                <CopyButton ref={copyButton} text={fresh.token} label="Copy token" variant="primary" onCopied={(ok) => ok && setCopied(true)} />
              </div>
              <div className="flex flex-wrap items-center justify-between gap-3">
                {/* The expiry the server granted, which is not always the one that was asked for: a
                    longer expiresIn is capped silently, and this answer is the authority on what the
                    reader actually got. */}
                <p className="min-w-0 flex-[1_1_260px] text-sm text-muted-foreground">
                  {`Expires ${dateFormat.format(new Date(fresh.expiresAt))}. Store it as `}
                  <code className="font-mono text-xs text-foreground">DROPSHELF_TOKEN</code> where the script runs.
                </p>
                {!guard && (
                  <Button variant="secondary" onClick={done}>
                    Done
                  </Button>
                )}
              </div>
              {guard && (
                <div role="alert" className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-card border border-warning-line bg-warning-soft p-3 text-sm text-warning">
                  <p className="min-w-0 flex-[1_1_260px]">You haven't copied this token. Once closed, it can't be shown again.</p>
                  <div className="flex gap-2">
                    <Button
                      ref={guardCancel}
                      variant="secondary"
                      size="sm"
                      onClick={() => {
                        setGuard(false)
                        pendingFocus.current = copyButton
                      }}
                    >
                      Cancel
                    </Button>
                    <Button variant="outline" size="sm" onClick={closeFresh}>
                      Close anyway
                    </Button>
                  </div>
                </div>
              )}
            </div>
          )}

          {personal.length > 0 && (
            <Rows labelledBy={ids.tokens} first="Name" last="Expires">
              {personal.map((t) => (
                <Row
                  key={t.id}
                  label={t.name}
                  fresh={fresh?.id === t.id}
                  line2={
                    <>
                      <code className="font-mono text-xs text-foreground">odp_{t.prefix}</code>
                      {dot}
                      <span>{`Created ${day(t.createdAt)}`}</span>
                    </>
                  }
                  lastUsed={t.lastUsedAt ? relative(now, new Date(t.lastUsedAt)) : 'Never used'}
                  // A token has no retention policy, only the lifetime the server gave it, and
                  // expiryOf reads the half-period rule out of the retention it is given. An empty
                  // one leaves the two absolute thresholds, 48 hours and 24 hours, which are the ones
                  // that mean anything about a credential.
                  ends={<ExpiryMark expiry={expiryOf({ expiresAt: t.expiresAt, retention: '' }, now)} />}
                  action="Revoke"
                  // Every row action names its object, so a screen reader is not read a column of
                  // identical Revokes. It says "Revoke token ci" where the confirming button in the
                  // dialog says "Revoke ci": two buttons under one name, with the dialog open, is a
                  // confirmation nothing tells apart from the thing it confirms.
                  actionLabel={`Revoke token ${t.name}`}
                  buttonRef={(el) => setRowButton(rowButtons.current, t.id, el)}
                  onAction={() => startRevoke(t)}
                />
              ))}
            </Rows>
          )}
          {empty && (
            <EmptyState
              icon={<KeyRound />}
              title="No tokens yet"
              text="Create one to deploy from a script, from CI or from an agent that can't sign in."
              action={canCreate ? createAction : undefined}
            />
          )}
        </section>
      )}

      {/* Shown while agent sign-in is on, and whenever a sign-in exists even if it has since been
          turned off, so an app can always be signed out from here. */}
      {ready && (apps.length > 0 || instance.data?.mcp.oauth) && (
        <section aria-labelledby={ids.apps} className="mt-10">
          <SectionHead id={ids.apps} title="Signed-in apps" line="Agents you signed in from. Each renews its own access until the date shown, or until you sign it out." />
          {apps.length > 0 ? (
            <Rows labelledBy={ids.apps} first="App" last="Signed in until">
              {apps.map((t) => {
                if (!t.oauth) return null
                const client = t.oauth.client
                // A sign-in renews its own hour-long token, so the date that means anything is when
                // renewing stops, not when the current token runs out. Its prefix is not shown for
                // the same reason: the token behind it is replaced every hour.
                const until = day(t.oauth.renewsUntil)
                return (
                  <Row
                    key={t.id}
                    label={client}
                    line2={<span>{`Signed in ${day(t.createdAt)}`}</span>}
                    lastUsed={t.lastUsedAt ? relative(now, new Date(t.lastUsedAt)) : 'Never used'}
                    ends={until}
                    endsNarrow={`Signed in until ${until}`}
                    action="Sign out"
                    actionLabel={`Sign out ${client}`}
                    buttonRef={(el) => setRowButton(rowButtons.current, t.id, el)}
                    onAction={() => startRevoke(t)}
                  />
                )
              })}
            </Rows>
          ) : (
            <p className="rounded-card border bg-card p-4 text-sm text-muted-foreground">No apps are signed in. Claude Code and Codex show up here once you connect them.</p>
          )}
        </section>
      )}

      <RevokeDialog token={revoking} now={now} pending={revoke.isPending} error={revoke.isError && !(revoke.error instanceof ApiError && revoke.error.status === 404) ? detailOf(revoke.error) : ''} fallback={revokeFallback} onCancel={closeRevoke} onConfirm={confirmRevoke} />
    </div>
  )
}

function setRowButton(map: Map<string, HTMLButtonElement>, id: string, el: HTMLButtonElement | null) {
  if (el) map.set(id, el)
  else map.delete(id)
}

/**
 * ConnectLine is the pointer to Connect: its own line under the title, with what matters first. With
 * agent sign-in, Claude Code and Codex need no token at all; without it, they need one from here.
 */
function ConnectLine({ oauth }: { oauth: boolean }) {
  return (
    <div className="@container mt-6">
      <div className="grid grid-cols-[32px_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-2 rounded-card border bg-card px-4 py-3 @max-[600px]:grid-cols-[32px_minmax(0,1fr)] @max-[600px]:items-start">
        <span aria-hidden="true" className="grid size-8 place-items-center rounded-full bg-accent-soft text-brand">
          <Plug className="size-4" />
        </span>
        <p className="text-sm text-muted-foreground">
          {oauth ? (
            <>
              <b className="font-semibold text-foreground">Connecting Claude Code or Codex?</b> They sign in with your Dropshelf account and need no token.
            </>
          ) : (
            <>
              <b className="font-semibold text-foreground">Connecting an agent?</b> This instance has no agent sign-in, so create a token for it, then follow Connect an agent.
            </>
          )}
        </p>
        <Link to="/connect" className={cn(buttonClass({ variant: 'outline', size: 'sm' }), '@max-[600px]:col-start-2 @max-[600px]:justify-self-start')}>
          Connect an agent
        </Link>
      </div>
    </div>
  )
}

function SectionHead({ id, title, line }: { id: string; title: string; line: string }) {
  return (
    <div className="mb-3">
      <h2 id={id} className="text-base font-semibold">
        {title}
      </h2>
      <p className="text-label text-muted-foreground">{line}</p>
    </div>
  )
}

/** Rows is one list: the drop list's card and header, folding into the name cell under 640px. */
function Rows({ labelledBy, first, last, children }: { labelledBy: string; first: string; last: string; children: ReactNode }) {
  return (
    <div className="@container overflow-hidden rounded-card border bg-card">
      <table aria-labelledby={labelledBy} className="w-full table-fixed text-left text-sm">
        <thead className={wide}>
          <tr className="h-9 border-b bg-subtle text-xs font-semibold text-muted-foreground">
            <th scope="col" className="px-4 font-semibold">{first}</th>
            <th scope="col" className="w-[150px] px-2 font-semibold">Last used</th>
            <th scope="col" className="w-[210px] px-2 font-semibold">{last}</th>
            <th scope="col" className="w-[112px] pr-4">
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  )
}

/**
 * Row is one two-line row: the name, then what tells it apart, with Last used and the end in their
 * columns, and the row's one action at 28px. Under 640px the two columns join the name cell as line 3.
 */
function Row({
  label,
  fresh = false,
  line2,
  lastUsed,
  ends,
  endsNarrow,
  action,
  actionLabel,
  buttonRef,
  onAction,
}: {
  label: string
  fresh?: boolean
  line2: ReactNode
  lastUsed: string
  ends: ReactNode
  endsNarrow?: ReactNode
  action: string
  actionLabel: string
  buttonRef: (el: HTMLButtonElement | null) => void
  onAction: () => void
}) {
  return (
    <tr aria-label={label} className={cn('h-16 border-t first:border-t-0 transition-colors duration-[120ms] hover:bg-subtle', fresh && 'bg-accent-soft hover:bg-accent-soft')}>
      <td className="min-w-0 px-4 py-2.5 align-middle">
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="font-semibold break-words">{label}</span>
          {fresh && <span className="inline-flex h-[22px] items-center rounded-full border border-accent-line bg-accent-soft px-2 text-xs font-semibold text-brand">New</span>}
        </span>
        <span className={cn('flex', sub)}>{line2}</span>
        <span className={cn(narrow, sub)}>
          <span>{lastUsed === 'Never used' ? lastUsed : `Last used ${lastUsed}`}</span>
          {dot}
          <span className="whitespace-nowrap">{endsNarrow ?? ends}</span>
        </span>
      </td>
      <td className={cn('px-2 text-label whitespace-nowrap text-muted-foreground', wide)}>{lastUsed}</td>
      <td className={cn('px-2 text-label whitespace-nowrap text-muted-foreground', wide)}>{ends}</td>
      <td className="w-[112px] pr-4 pl-2 text-right align-middle @max-[639px]:w-[104px]">
        <Button ref={buttonRef} variant="outline" size="sm" aria-label={actionLabel} onClick={onAction}>
          {action}
        </Button>
      </td>
    </tr>
  )
}

/** Skeleton holds three rows' place while the list loads, so the page does not jump when it lands. */
function Skeleton() {
  const bar = 'block rounded-sm bg-muted'
  return (
    <div className="mt-10">
      <p role="status" className="sr-only">
        Loading tokens
      </p>
      <div aria-hidden="true" className="overflow-hidden rounded-card border bg-card">
        {[38, 30, 44].map((w, i) => (
          <div key={w} className={cn('flex h-16 items-center gap-4 px-4', i > 0 && 'border-t')}>
            <span className="min-w-0 flex-1">
              <span className={cn(bar, 'h-3.5')} style={{ width: `${w}%` }} />
              <span className={cn(bar, 'mt-2 h-3')} style={{ width: `${w + 12}%` }} />
            </span>
            <span className={cn(bar, 'h-7 w-16')} />
          </div>
        ))}
      </div>
    </div>
  )
}

/**
 * RevokeDialog confirms a revoke, or a sign-out for an app, and repeats what tells the entry apart
 * (the prefix, or when it was signed in, and when it was last used), so the reader confirms the
 * right one. A refusal says the entry still works.
 */
function RevokeDialog({
  token,
  now,
  pending,
  error,
  fallback,
  onCancel,
  onConfirm,
}: {
  token: Token | null
  now: Date
  pending: boolean
  error: string
  fallback: RefObject<HTMLElement | null>
  onCancel: () => void
  onConfirm: (t: Token) => void
}) {
  const client = token?.oauth?.client
  const verb = client ? 'Sign out' : 'Revoke'
  const label = client ?? token?.name ?? ''
  const used = token?.lastUsedAt ? relative(now, new Date(token.lastUsedAt)) : 'Never used'
  return (
    <Dialog
      open={token !== null}
      onOpenChange={(o) => {
        if (!o) onCancel()
      }}
      title={`${verb} ${label}`}
      description={client ? `${client} is signed out at once and has to sign in again to use Dropshelf.` : "Anything using this token stops working at once. This can't be undone."}
      fallbackFocus={fallback}
    >
      {token && (
        <p className="text-sm text-muted-foreground">
          {client ? `Signed in ${day(token.createdAt)}` : <code className="font-mono text-xs text-foreground">odp_{token.prefix}</code>}
          {' · '}
          {used === 'Never used' ? used : `Last used ${used}`}
        </p>
      )}
      {error && (
        <p role="alert" className="flex items-start gap-2 rounded-card border border-danger-line bg-danger-soft px-3 py-2.5 text-sm text-danger">
          <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          <span>{`${label} was not ${client ? 'signed out, so it is still signed in' : 'revoked, so it still works'}. ${error}`}</span>
        </p>
      )}
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={onCancel}>
          Cancel
        </Button>
        <Button variant="danger" loading={pending} onClick={() => token && onConfirm(token)}>
          {`${verb} ${label}`}
        </Button>
      </div>
    </Dialog>
  )
}
