import { useSetBookmark, useSetLike } from '../../api/queries'
import type { Site } from '../../api/types'

const btn =
  'rounded-md border border-gray-300 px-2 py-1 text-sm hover:bg-gray-50 disabled:text-gray-400 aria-pressed:border-brand aria-pressed:bg-blue-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand'

/**
 * ReactionButtons are the like and the bookmark for one site: two toggles, each naming the site so a
 * list of them does not announce twenty buttons called "Like" with nothing to tell them apart, and
 * each reporting its state through aria-pressed rather than through the word alone.
 *
 * The count next to the like is everyone's and comes from the site the caller was handed, which is
 * the server's answer: nothing here adds one on a click, because two people can like at once and a
 * guessed number is a number no other screen agrees with. The bookmark carries no count at all,
 * because it is the reader's own and appears in nobody else's answer.
 */
export default function ReactionButtons({ site }: { site: Site }) {
  const like = useSetLike(site.slug)
  const mark = useSetBookmark(site.slug)
  const s = site.social
  return (
    <span className="inline-flex gap-1">
      <button type="button" aria-pressed={s.likedByMe} aria-label={`Like ${site.slug}`} disabled={like.isPending} onClick={() => like.mutate(!s.likedByMe)} className={btn}>
        {s.likedByMe ? 'Liked' : 'Like'} {s.likes}
      </button>
      <button type="button" aria-pressed={s.bookmarkedByMe} aria-label={`Bookmark ${site.slug}`} disabled={mark.isPending} onClick={() => mark.mutate(!s.bookmarkedByMe)} className={btn}>
        {s.bookmarkedByMe ? 'Bookmarked' : 'Bookmark'}
      </button>
    </span>
  )
}
