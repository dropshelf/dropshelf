import { useEffect, useState } from 'react'

/**
 * useDebounced is value once it has held still for ms: the search field's words as the server
 * should see them, one request per pause rather than one per keystroke. The first value is given
 * back at once.
 */
export function useDebounced<T>(value: T, ms: number): T {
  const [settled, setSettled] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return settled
}
