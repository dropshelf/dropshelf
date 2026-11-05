import { useInstance } from '../api/queries'
import { slotComponents } from '../lib/extend'

/** Slot renders every component registered for name (lib/extend) that the server's features serve, with props, or nothing. */
export function Slot<P extends object>({ name, ...props }: { name: string } & P) {
  const cs = slotComponents(name, useInstance().data?.features)
  if (!cs.length) return null
  return (
    <>
      {cs.map((C, i) => (
        <C key={i} {...props} />
      ))}
    </>
  )
}
