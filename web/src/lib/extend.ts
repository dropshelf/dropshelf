import type { LucideIcon } from 'lucide-react'
import { Building2 } from 'lucide-react'
import type { ComponentType, RefObject } from 'react'
import type { AdminUser, GrantRef, Notification } from '../api/types'

/*
 * The dashboard's extension points, the web half of the server's registries. A module under
 * src/extensions/<name>/index.ts is loaded before the app renders (main.tsx) and registers into these
 * from its top level. The dashboard fills them with its own entries below, so each has a built-in
 * user; with nothing more registered, every slot renders nothing.
 */

// ---- Features: an entry may name the server feature it needs (the instance's features list); it is
// left out while the server does not serve that feature, and an entry naming none is always in.

/** served is whether an entry that needs feature is in, given the features the server serves. */
export function served(feature: string | undefined, features: readonly string[] | undefined): boolean {
  return !feature || (features ?? []).includes(feature)
}

// ---- Slots: named places a page renders whatever is registered for them, in order.

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type SlotEntry = { component: ComponentType<any>; feature?: string }

const slots = new Map<string, SlotEntry[]>()

/** registerSlot adds a component to a named place, shown only while the server serves feature when one is named. */
export function registerSlot<P>(name: string, component: ComponentType<P>, feature?: string) {
  slots.set(name, [...(slots.get(name) ?? []), { component, feature }])
}

/** slotComponents are the components registered for name that the features serve, in order. */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export function slotComponents(name: string, features: readonly string[] | undefined): ComponentType<any>[] {
  return (slots.get(name) ?? []).filter((e) => served(e.feature, features)).map((e) => e.component)
}

/** The slots the dashboard renders, with the props each passes. */
export type SlotProps = {
  'admin.user.drops': { user: AdminUser }
  'admin.user.bytes': { user: AdminUser }
  'admin.user.actions': { user: AdminUser; fallbackFocus: RefObject<HTMLElement | null> }
  'admin.drop.actions': { slug: string; fallbackFocus: RefObject<HTMLElement | null> }
  'grants.notice': { kinds: string[] }
  'source.mcp.rules': { access: string; onAccess: (v: string) => void }
  'viewer.data.access': { slug: string; onChanged: () => void }
  'drop.data.sources': { slug: string }
  'grant.picker.notice': Record<string, never>
}

// ---- Grant kinds: how a kind of grantee looks and is picked.

export type GranteeOption = { ref: GrantRef; name: string; line2: string }

export type GrantKindUI = {
  kind: string
  /** icon draws the grantee on a muted circle; without one the grantee is a person with an avatar. */
  icon?: LucideIcon
  /** lines are the grantee's two lines in a list: the name, and what it is. */
  lines: (value: string) => { name: string; line2: string }
  /** short names the grantee in a table cell. */
  short: (value: string) => string
  /** phrase names the grantee in a sentence. */
  phrase: (value: string) => string
  /**
   * useOptions are the picker's choices of this kind; a hook, called on every render of the picker
   * for every registered kind, so hooks keep their order. served is whether the server serves the
   * kind's feature: when it does not, the choices are not shown and nothing need be fetched.
   */
  useOptions?: (served: boolean) => GranteeOption[]
  /** typed turns what was typed into a grantee of this kind, when it can be one. */
  typed?: (text: string) => GranteeOption | null
  /** feature is the server feature the kind needs to be offered. */
  feature?: string
}

const grantKinds = new Map<string, GrantKindUI>()

/** registerGrantKind adds or replaces how a kind of grantee looks. */
export function registerGrantKind(k: GrantKindUI) {
  grantKinds.set(k.kind, k)
}

/** grantKindUI is a kind's look, or a plain one for a kind the dashboard does not know. */
export function grantKindUI(kind: string): GrantKindUI {
  return (
    grantKinds.get(kind) ?? {
      kind,
      lines: (v) => ({ name: v || kind, line2: kind }),
      short: (v) => (v ? `${v} (${kind})` : kind),
      phrase: (v) => (v ? `${kind} ${v}` : kind),
    }
  )
}

/** grantKindList is every registered kind, in registration order; served tells which are offered. */
export function grantKindList(): GrantKindUI[] {
  return [...grantKinds.values()]
}

// ---- Policies: the rules a grant may carry for the queries that run under it.

export type PolicyUI = {
  value: string
  title: string
  help: string
  /** holds is whether a new query under the policy waits for an admin. */
  holds: boolean
  /** feature is the server feature the policy needs to be offered. */
  feature?: string
}

const policies = new Map<string, PolicyUI>()

/** registerPolicy adds a policy a grant may carry. */
export function registerPolicy(p: PolicyUI) {
  policies.set(p.value, p)
}

/** policyUI is a policy's look; one the dashboard does not know reads as holding, as the server reads it. */
export function policyUI(value: string | undefined): PolicyUI {
  const v = value || 'open'
  return policies.get(v) ?? { value: v, title: v, help: '', holds: true }
}

/** policyList is every registered policy the features serve, open first. */
export function policyList(features: readonly string[] | undefined): PolicyUI[] {
  return [...policies.values()].filter((p) => served(p.feature, features))
}

// ---- Notification kinds: what a line says, its icon and where it opens.

export type NotificationUI = {
  icon: LucideIcon
  sentence: (n: Notification) => { who: string; rest: string; drop: string; after?: string }
  href: (n: Notification) => string
  secondLine: (n: Notification) => { text: string; mono?: boolean; quoted?: boolean } | null
}

const notifications = new Map<string, NotificationUI>()

/** registerNotification adds how a kind of notification line reads. */
export function registerNotification(kind: string, ui: NotificationUI) {
  notifications.set(kind, ui)
}

/** notificationUI is a registered kind's look, or undefined for the dashboard's own kinds. */
export function notificationUI(kind: string): NotificationUI | undefined {
  return notifications.get(kind)
}

// ---- The dashboard's own entries.

registerGrantKind({
  kind: 'everyone',
  icon: Building2,
  lines: () => ({ name: 'Everyone', line2: 'Every signed-in member' }),
  short: () => 'Everyone',
  phrase: () => 'everyone',
  useOptions: () => [{ ref: { kind: 'everyone' } as GrantRef, name: 'Everyone', line2: 'Every signed-in member' }],
})
registerGrantKind({
  kind: 'email',
  lines: (v) => ({ name: v, line2: v }),
  short: (v) => v,
  phrase: (v) => v,
  typed: (text) => {
    const q = text.trim().toLowerCase()
    return q.includes('@') ? { ref: { kind: 'email', value: q } as GrantRef, name: `Use ${q}`, line2: 'Not signed in yet' } : null
  },
})
registerPolicy({ value: 'open', title: 'Open', help: 'A query serves as soon as the drop is deployed.', holds: false })
