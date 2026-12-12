import { useState } from 'react'
import { initialsOf } from '../../lib/people'
import { cn } from './cn'
import { hueOf } from './hue'

const sizes = { 16: 'size-4 text-[7px]', 18: 'size-[18px] text-[8px]', 20: 'size-5 text-[9px]', 24: 'size-6 text-[10px]', 28: 'size-7 text-[11px]', 32: 'size-8 text-xs', 80: 'size-20 text-2xl', 96: 'size-24 text-[34px] max-sm:size-20 max-sm:text-[29px]' }

/**
 * Avatar is a member's picture: the one the caller has (an uploaded picture wins over the identity
 * provider's, which is the caller's choice to make), else the avatar route for the member's id, which
 * answers 404 when nothing was uploaded and so falls back to initials, else initials. alt is empty on
 * purpose: the name is always beside the picture, and a picture that repeats it is one more thing for
 * a screen reader to read out. The initials sit on the member's own colour (hueOf).
 * Their line is as tall as their letters: the line height of the text around a small circle is
 * taller than the circle, and would push them below its middle.
 *
 * 96 is the profile's size, and it is 80 under 640px, where the profile stacks the picture above the
 * name.
 */
export default function Avatar({ name, email, src, userId, size = 24, className = '' }: { name: string; email: string; src?: string | null; userId?: string; size?: keyof typeof sizes; className?: string }) {
  const [broken, setBroken] = useState<string | null>(null)
  const url = src ?? (userId ? `/api/v1/users/${encodeURIComponent(userId)}/avatar` : null)
  const box = cn('inline-grid shrink-0 place-items-center overflow-hidden rounded-full', sizes[size], className)
  if (url && broken !== url) {
    return <img src={url} alt="" onError={() => setBroken(url)} className={cn(box, 'object-cover')} />
  }
  return (
    <span aria-hidden="true" style={{ background: hueOf(email || name) }} className={cn(box, 'leading-none font-semibold text-white')}>
      {initialsOf(name, email)}
    </span>
  )
}
