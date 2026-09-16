import { useEffect, useState } from 'react'

/**
 * useDebounced is the value as it was ms milliseconds ago, which is what a name field being typed
 * into asks the server about. It lives here rather than in each form because both the deploy form
 * and the rename dialog check a name the same way, and two copies of a timer are two chances for the
 * two screens to settle on different delays.
 */
export function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}
