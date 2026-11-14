/**
 * PinGlyph is the page pin's teardrop as a 16px line icon, the comment box's Pin to page (option 1 of
 * the comment tools options): the same 24-unit grid, stroke 2 and round joins as the lucide icons
 * beside it, so it sits level with Change request. The teardrop is a 19-unit square, radius 2 at its
 * point (top left, the page pin's 3/26) and 9.5 elsewhere. The plus sits half a unit toward the round
 * end: the straight top and left edges make a mathematically centred plus look crowded toward the
 * point.
 *
 * filled draws the teardrop solid in currentColor with the mark knocked out in the panel's foreground
 * colour (the picking state); mark is a plus to add a spot, a dot for a spot already picked, or none
 * for the solid teardrop a pinned comment's number carries in the thread.
 */
export default function PinGlyph({ filled = false, mark = 'plus', className = 'size-4' }: { filled?: boolean; mark?: 'plus' | 'dot' | 'none'; className?: string }) {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className={className}>
      <path d="M2.5 4.5a2 2 0 0 1 2-2H12a9.5 9.5 0 0 1 9.5 9.5a9.5 9.5 0 0 1-9.5 9.5a9.5 9.5 0 0 1-9.5-9.5Z" fill={filled ? 'currentColor' : 'none'} />
      {mark === 'none' ? null : mark === 'plus' ? (
        <path d="M9.5 12.5h6M12.5 9.5v6" className={filled ? 'stroke-primary-foreground' : undefined} />
      ) : (
        <circle cx="12.5" cy="12.5" r="2" stroke="none" className={filled ? 'fill-primary-foreground' : 'fill-current'} />
      )}
    </svg>
  )
}
