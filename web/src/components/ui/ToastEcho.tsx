import { useEffect, useId, useState } from 'react'
import { useToastEcho } from '../../hooks/useToast'

/**
 * ToastEcho sits inside every modal's content. Radix hides everything outside an open modal from
 * assistive technology, so the toast region is not announced while one is up; this hidden live
 * region mirrors the current toast instead, in the most recently opened modal only, so a sheet over
 * the viewer announces once (design 2026-10-18 section 7). The visible toast stays where it is.
 */
export default function ToastEcho() {
  const id = useId()
  const { current, top, register } = useToastEcho()
  useEffect(() => register(id), [id, register])
  // The toast on screen when this modal became top is not this modal's to announce: it was said
  // already, by the modal that was top then or by the region. Only a later one is echoed here. The
  // mark is taken the moment the modal becomes top, as state adjusted during render.
  const isTop = top === id
  const [since, setSince] = useState<{ top: boolean; nth: number }>({ top: false, nth: 0 })
  if (since.top !== isTop) setSince({ top: isTop, nth: current?.nth ?? 0 })
  const mine = isTop && current && current.nth > since.nth ? current : null
  return (
    <div data-toast-echo aria-live={mine?.role === 'alert' ? 'assertive' : 'polite'} aria-atomic="true" className="sr-only">
      {mine?.message ?? ''}
    </div>
  )
}
