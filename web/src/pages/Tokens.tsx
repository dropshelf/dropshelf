import { useId, useRef, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { detailOf } from '../api/client'
import { useCreateToken, useInstance, useRevokeToken, useTokens } from '../api/queries'
import type { Instance, NewToken, Token } from '../api/types'
import ExpiryMark from '../components/ExpiryMark'
import Button from '../components/ui/Button'
import CopyButton from '../components/ui/CopyButton'
import Dialog from '../components/ui/Dialog'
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
 * always in the list, because the select falls back to it: a value matching no option is a control
 * that shows one lifetime and submits another, which is the mismatch the retention selector already
 * spent a round closing. The server refuses a config whose defaultTTL is above its maxTTL, so adding
 * the default cannot widen the ceiling.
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

const cell = 'whitespace-nowrap py-2 pr-3 text-sm'
const th = 'whitespace-nowrap py-2 pr-3 font-medium'

/**
 * Tokens is spec 11's personal access token screen: create one with a name and a lifetime the
 * instance allows, copy the plaintext in the one moment it exists, and see and revoke the rest.
 *
 * A token is the only credential this dashboard ever shows the reader, so two things are deliberate.
 * The plaintext is on screen once, in a live region, and there is no second chance to read it, which
 * is the server's behaviour and not a limitation of this page. And every row says when its token
 * expires in words rather than only as a date, so a credential that stopped working last month does
 * not read as one that is still live.
 */
export default function Tokens() {
  const instance = useInstance()
  const tokens = useTokens()
  const create = useCreateToken()
  const revoke = useRevokeToken()
  const [name, setName] = useState('')
  const [expiresIn, setExpiresIn] = useState<string | null>(null)
  const [fresh, setFresh] = useState<NewToken | null>(null)
  const [revoking, setRevoking] = useState<Token | null>(null)
  const nameId = useId()
  const expiryId = useId()

  // Where the focus goes when the row that opened the revoke dialog has gone with the revoke, and
  // revoking the last token takes the table with it. The heading is on screen in every state this
  // page has, and it names what the reader was working on. tabIndex -1 makes it focusable to script
  // without putting a heading into the Tab order, where it does not belong.
  const heading = useRef<HTMLHeadingElement>(null)

  const rules = instance.data?.tokens
  const options = rules ? lifetimes(rules) : []
  const selected = expiresIn ?? rules?.defaultTTL ?? ''
  const now = new Date()

  function submit(e: FormEvent) {
    e.preventDefault()
    create.mutate(
      { name: name.trim(), expiresIn: selected },
      {
        onSuccess: (t) => {
          setFresh(t)
          setName('')
        },
      },
    )
  }

  // One close for Cancel, for Escape and for a revoke that worked, so a refusal cannot follow the
  // dialog to the next token: Cancel is a button and does not go through onOpenChange, so a reset
  // written there alone would leave the last error under the dialog the reader opens next.
  function closeRevoke() {
    revoke.reset()
    setRevoking(null)
  }

  return (
    <div className="space-y-6">
      <h1 ref={heading} tabIndex={-1} className="text-xl font-semibold focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand">
        Personal access tokens
      </h1>
      <p className="text-sm text-muted-foreground">
        A token lets a script or an agent deploy as you. Send it as <code className="font-mono">Authorization: Bearer</code>. Tokens always expire and can be revoked here.
        To use dropshelf from Claude Code or Codex, see{' '}
        <Link to="/connect" className="text-brand underline">
          Connect an agent
        </Link>
        : they sign in without a token, and each app you sign in from is listed here too.
      </p>

      {/* The form's bounds are the instance's, so it is not put up before they arrive. Rendering it
          against a guessed default would offer a lifetime this instance may cap without a word. */}
      {rules && (
        <form onSubmit={submit} className="flex flex-wrap items-end gap-3 rounded-card border bg-card p-4">
          <div className="text-sm">
            <label htmlFor={nameId} className="block font-medium">
              Name
            </label>
            {/* maxLength counts UTF-16 code units and the server counts 64 runes, so this is a soft
                guard for the ordinary case and the server has the last word: its 400 is what the
                reader sees for a name this attribute let through. */}
            <input
              id={nameId}
              value={name}
              onChange={(e) => setName(e.target.value)}
              maxLength={64}
              required
              className="mt-1 w-56 rounded-sm border border-input bg-card px-2 py-1"
              placeholder="ci, laptop, claude"
            />
          </div>
          <div className="text-sm">
            <label htmlFor={expiryId} className="block font-medium">
              Expires in
            </label>
            <select id={expiryId} value={selected} onChange={(e) => setExpiresIn(e.target.value)} className="mt-1 rounded-sm border border-input bg-card px-2 py-1">
              {options.map((c) => (
                <option key={c} value={c}>
                  {lifetimeLabel(c)}
                </option>
              ))}
            </select>
          </div>
          <Button type="submit" disabled={create.isPending || name.trim() === ''}>
            Create token
          </Button>
          {create.isError && (
            <p role="alert" className="w-full text-sm text-danger">
              {detailOf(create.error)}
            </p>
          )}
        </form>
      )}

      {/* Always in the page, empty or not: a live region has to be there before its content changes
          or the change is never announced, and the one thing on this screen a reader must act on at
          once is a plaintext that will not be shown again. */}
      <div aria-live="polite">
        {fresh && (
          <div className="space-y-2 rounded-card border border-success-line bg-success-soft p-4">
            <p className="text-sm font-medium">Your new token, shown once. Copy it now.</p>
            <div className="flex flex-wrap items-center gap-2">
              <code className="break-all rounded bg-card px-2 py-1 font-mono text-sm">{fresh.token}</code>
              <CopyButton text={fresh.token} label="Copy token" />
              <Button variant="outline" onClick={() => setFresh(null)}>
                Done
              </Button>
            </div>
            {/* The expiry the server granted, which is not always the one that was asked for: a
                longer expiresIn is capped silently, and this answer is the authority on what the
                reader actually got. */}
            <p className="text-sm text-muted-foreground">{`Expires ${dateFormat.format(new Date(fresh.expiresAt))}`}</p>
          </div>
        )}
      </div>

      {tokens.isPending && (
        <p role="status" className="text-sm text-muted-foreground">
          Loading tokens
        </p>
      )}
      {/* The read has retries off, so the reason is on screen at once and asking again is the
          reader's own move rather than something they wait behind. */}
      {tokens.isError && (
        <div className="space-y-2 rounded-card border border-danger-line bg-danger-soft p-4">
          <p role="alert" className="text-sm text-danger">
            The tokens could not be loaded. {detailOf(tokens.error)}
          </p>
          <Button variant="outline" onClick={() => void tokens.refetch()}>
            Try again
          </Button>
        </div>
      )}
      {tokens.data && tokens.data.items.length > 0 && (
        <div className="overflow-x-auto rounded-card border bg-card">
          <table className="w-full text-left">
            <thead className="text-xs uppercase text-muted-foreground">
              <tr>
                <th scope="col" className="px-3 py-2 font-medium">Name</th>
                <th scope="col" className={th}>Token</th>
                <th scope="col" className={th}>Created</th>
                <th scope="col" className={th}>Last used</th>
                <th scope="col" className={th}>Expires</th>
                <th scope="col" className={th}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {tokens.data.items.map((t) => (
                <tr key={t.id} className="border-t">
                  <td className="px-3 py-2 text-sm font-medium">{t.name}</td>
                  {/* The prefix with the scheme in front of it, which is how the token appears in a
                      log or a CI variable: eight characters is enough to recognise one and not
                      enough to use it. A sign-in from an MCP client has no prefix worth showing,
                      because its access token is replaced every hour. */}
                  {t.oauth ? (
                    <td className={`${cell} text-muted-foreground`}>Signed in from the app</td>
                  ) : (
                    <td className={`${cell} font-mono text-muted-foreground`}>odp_{t.prefix}</td>
                  )}
                  <td className={`${cell} text-muted-foreground`}>{dateFormat.format(new Date(t.createdAt))}</td>
                  <td className={`${cell} text-muted-foreground`}>{t.lastUsedAt ? relative(now, new Date(t.lastUsedAt)) : 'Never used'}</td>
                  {/* A token has no retention policy, only the lifetime the server gave it, and
                      expiryOf reads the half-period rule out of the retention it is given. An empty
                      one leaves spec 18's two absolute thresholds, 48 hours and 24 hours, which are
                      the ones that mean anything about a credential. */}
                  {/* A sign-in renews its own hour-long token, so the date that means anything is
                      when renewing stops, not when the current token runs out. */}
                  <td className={cell}>
                    {t.oauth ? (
                      <span className="text-muted-foreground">{`Renews until ${dateFormat.format(new Date(t.oauth.renewsUntil))}`}</span>
                    ) : (
                      <ExpiryMark expiry={expiryOf({ expiresAt: t.expiresAt, retention: '' }, now)} />
                    )}
                  </td>
                  <td className="whitespace-nowrap py-2 pr-3 text-right">
                    {/* Every row action names its object, so a screen reader is not read a column of
                        identical Revokes. It says "Revoke token ci" where the confirming button in
                        the dialog says "Revoke ci": two buttons under one name, with the dialog
                        open, is a confirmation nothing tells apart from the thing it confirms. */}
                    <Button variant="outline" aria-label={`Revoke token ${t.name}`} onClick={() => setRevoking(t)}>
                      Revoke
                    </Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {tokens.data && tokens.data.items.length === 0 && (
        <p className="rounded-card border border-dashed border-input p-6 text-sm text-muted-foreground">
          No tokens yet. Create one above to deploy from a script, from CI or from an agent.
        </p>
      )}

      <Dialog
        open={revoking !== null}
        onOpenChange={(o) => {
          if (!o) closeRevoke()
        }}
        title={`Revoke ${revoking?.name ?? ''}`}
        description={
          revoking?.oauth
            ? `${revoking.oauth.client} is signed out at once and has to sign in again to use dropshelf.`
            : 'Anything using this token stops working at once. This cannot be undone.'
        }
        fallbackFocus={heading}
      >
        {revoke.isError && (
          <p role="alert" className="text-sm text-danger">
            {detailOf(revoke.error)}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={closeRevoke}>
            Cancel
          </Button>
          <Button variant="danger" disabled={revoke.isPending} onClick={() => revoking && revoke.mutate(revoking.id, { onSuccess: () => closeRevoke() })}>
            Revoke {revoking?.name}
          </Button>
        </div>
      </Dialog>
    </div>
  )
}
