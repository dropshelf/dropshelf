import { useId, useState, type ChangeEvent, type FormEvent } from 'react'
import { useParams } from 'react-router'
import { ApiError, detailOf } from '../api/client'
import { useInstance, useMe, useRemoveAvatar, useUpdateBio, useUploadAvatar, useUser } from '../api/queries'
import type { User } from '../api/types'
import DropGrid from '../components/drops/DropGrid'
import { useUserDrops } from '../api/queries'
import { useNavigate } from 'react-router'
import Button from '../components/ui/Button'
import { byteLength } from '../lib/format'

/**
 * capOf is the upload limit as a sentence, rounded down. Rounding down is the whole point: this line
 * is a promise about what the server will take, and a cap of 2097152 bytes read back as "2.1 MB"
 * would be a promise the server breaks with a 413 on a file of exactly that size. Decimal units,
 * which is what formatBytes and the deploy limits already mean by MB.
 */
function capOf(bytes: number): string {
  return bytes >= 1_000_000 ? `${Math.floor(bytes / 1_000_000)} MB` : `${Math.floor(bytes / 1000)} kB`
}

/**
 * Profile is one member's page: picture, name, bio, and their drops as this reader may see them. On
 * the reader's own page it also holds the bio form, the picture upload and their bookmarks.
 *
 * The bookmarks are the one thing here that is a rule rather than a preference. They are private, and
 * the privacy is the server's: /api/v1/me/bookmarks reads the member off the session and never off a
 * parameter. This page's part is not to ask at all when the page is not the reader's own, which is
 * what the `own` guard below does, and useBookmarks takes no id, so there is no way to ask wrongly.
 *
 * The member's drops come from /api/v1/users/{id}/drops rather than from the caller's own list
 * filtered here, because visibility is the server's decision: that route answers with what the asking
 * member may see, which is not what the owner may see. Nothing is filtered in this browser.
 *
 * The uploaded picture wins over the identity provider's, and initials stand in when there is
 * neither. The picture's URL is always the server's own avatarUrl, hash and all; it is never built
 * here, because only the server knows whether there is a picture and which version of it is current.
 */
export default function Profile() {
  const { id = '' } = useParams()
  const user = useUser(id)
  const me = useMe()
  const instance = useInstance()
  const bioId = useId()
  const fileId = useId()
  const updateBio = useUpdateBio()
  const upload = useUploadAvatar()
  const remove = useRemoveAvatar()
  // null means untouched, so the field shows the saved bio and Save has nothing to do. Anything else
  // is what this reader has typed, the empty string included.
  const [bio, setBio] = useState<string | null>(null)

  if (user.isPending || me.isPending || instance.isPending) return <p role="status" className="text-muted-foreground">Loading</p>
  if (user.isError && user.error instanceof ApiError && user.error.status === 404) {
    return <p role="alert" className="text-danger">There is no member with that id.</p>
  }
  if (user.isError) return <p role="alert" className="text-danger">This profile could not be loaded. {detailOf(user.error)}</p>
  if (me.isError || instance.isError) return <p role="alert" className="text-danger">Your account could not be loaded.</p>

  const u = user.data
  const own = u.id === me.data.id
  const picture = u.avatarUrl ?? u.picture
  const initials = (u.name || u.email).slice(0, 2).toUpperCase()
  const bioValue = bio ?? u.bio
  // Counted in bytes and trimmed first, because that is how the server counts and what it stores.
  const maxBio = instance.data.profiles.maxBioBytes
  const typed = bioValue.trim()
  const usedBio = byteLength(typed)
  const bioTooLong = usedBio > maxBio

  function saveBio(e: FormEvent) {
    e.preventDefault()
    if (bioTooLong) return
    updateBio.mutate(typed, { onSuccess: () => setBio(null) })
  }

  // The value is cleared afterwards so that choosing the same file twice is two uploads rather than
  // one and then silence: a file input fires no change event when the chosen file has not changed.
  function chooseFile(e: ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0]
    if (f) upload.mutate(f)
    e.target.value = ''
  }

  return (
    <div className="space-y-8">
      <section className="flex items-start gap-4">
        {/* alt is empty on purpose: the name is right beside it, and a picture that repeats the
            name is one more thing for a screen reader to read out and nothing more to know. */}
        {picture ? (
          <img src={picture} alt="" className="h-20 w-20 rounded-full object-cover" />
        ) : (
          <span aria-hidden="true" className="grid h-20 w-20 place-items-center rounded-full bg-primary text-2xl text-primary-foreground">{initials}</span>
        )}
        <div className="space-y-1">
          <h1 className="text-2xl font-semibold">{u.name || u.email}</h1>
          <p className="text-sm text-muted-foreground">{u.email}</p>
          {/* On the reader's own page the bio is in the form below, so it is not also printed here. */}
          {!own && u.bio && <p className="whitespace-pre-wrap break-words text-sm">{u.bio}</p>}
        </div>
      </section>

      {own && (
        <section className="space-y-4 rounded-card border bg-card p-4">
          <form onSubmit={saveBio} className="space-y-2">
            <label htmlFor={bioId} className="block text-sm font-medium">Bio</label>
            <textarea
              id={bioId}
              value={bioValue}
              onChange={(e) => setBio(e.target.value)}
              rows={3}
              aria-describedby={`${bioId}-count`}
              className="block w-full max-w-xl rounded-sm border border-input bg-card px-2 py-1 text-sm"
            />
            <p id={`${bioId}-count`} className={`text-xs ${bioTooLong ? 'text-danger' : 'text-muted-foreground'}`}>
              {usedBio} of {maxBio} bytes. Accented and non-Latin letters take more than one byte each.
            </p>
            {bioTooLong && <p role="alert" className="text-sm text-danger">This bio is too long by {usedBio - maxBio} bytes.</p>}
            {updateBio.isError && <p role="alert" className="text-sm text-danger">{detailOf(updateBio.error)}</p>}
            <div className="flex max-w-xl justify-end">
              <Button type="submit" disabled={updateBio.isPending || bio === null || bioTooLong}>Save bio</Button>
            </div>
          </form>
          <div className="space-y-2 text-sm">
            <label htmlFor={fileId} className="block font-medium">Upload a picture</label>
            {/* Disabled while the PUT is in flight, the way every other control on this branch is
                disabled by its own mutation's isPending. A two megabyte image on a slow link is
                seconds of nothing happening otherwise, and a second choice in that window is a
                second overlapping upload: the server takes the last write, so nothing is corrupted,
                but an interface that invites the race is still the wrong one. */}
            <input id={fileId} type="file" accept="image/png,image/jpeg,image/webp" className="block" disabled={upload.isPending} onChange={chooseFile} />
            {upload.isPending && <p role="status" className="text-muted-foreground">Uploading your picture</p>}
            {/* The types and the size are the server's own, read from the instance answer, so this
                line cannot drift into offering an upload the server would refuse. */}
            <p className="text-muted-foreground">PNG, JPEG or WebP, up to {capOf(instance.data.profiles.maxAvatarBytes)}.</p>
            {upload.isError && <p role="alert" className="text-danger">{detailOf(upload.error)}</p>}
            {/* Offered only for an uploaded picture: the identity provider's is not this member's to
                remove, and there is nothing behind the button when nothing was uploaded. */}
            {u.avatarUrl && (
              <Button variant="outline" disabled={remove.isPending} onClick={() => remove.mutate()}>
                Remove picture
              </Button>
            )}
            {remove.isError && <p role="alert" className="text-danger">{detailOf(remove.error)}</p>}
          </div>
        </section>
      )}

      <MemberDrops id={u.id} me={me.data} />
    </div>
  )
}

/**
 * MemberDrops is the member's drops as this reader may see them, as a card grid under the member's
 * name: a section, so the page keeps one h1. The route answers with what the asking member may
 * see, which is why a member with restricted drops can read as empty here, and the sentence says
 * which of the two it is. The reader's own bookmarks live on the Bookmarks page, not here.
 */
function MemberDrops({ id, me }: { id: string; me: User }) {
  const drops = useUserDrops(id, '')
  const navigate = useNavigate()
  const items = drops.data?.pages.flatMap((p) => p.items) ?? []
  return (
    <section aria-labelledby="member-drops" className="space-y-3">
      <h2 id="member-drops" className="text-xl font-semibold">
        Drops
      </h2>
      {drops.isPending && (
        <p role="status" className="text-sm text-muted-foreground">
          Loading drops
        </p>
      )}
      {drops.isError && (
        <p role="alert" className="text-sm text-danger">
          The drops could not be loaded. {detailOf(drops.error)}
        </p>
      )}
      {drops.isSuccess && items.length === 0 && <p className="rounded-card border border-dashed border-input p-6 text-sm text-muted-foreground">This member has no drops you can see.</p>}
      {items.length > 0 && <DropGrid drops={items} me={me} page="yours" states={{}} onOpen={(slug, where) => void navigate(`/drops/${encodeURIComponent(slug)}${where === 'overview' ? '' : `#${where}`}`, { state: { page: 'yours' } })} />}
      {drops.hasNextPage && (
        <Button variant="outline" onClick={() => void drops.fetchNextPage()} loading={drops.isFetchingNextPage}>
          Load more
        </Button>
      )}
    </section>
  )
}
