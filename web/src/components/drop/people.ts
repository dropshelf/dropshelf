import type { Role } from '../../api/types'

/** roleLabel is a person's access in the people list, in the words of the role menu. */
export const roleLabel: Record<Role, string> = { viewer: 'Can view', editor: 'Can edit' }

// A person's row (the prototype's .person-row): a 28px picture, the name over the address, the role
// at the right, and a hairline between rows.
export const row = 'grid grid-cols-[28px_1fr_auto] items-center gap-2.5 py-[7px] shadow-[0_-1px_0_var(--line)] first:shadow-none'

/**
 * roleBtn is the trigger of the Can view / Can edit menu (design-system.html, People field,
 * .rolebtn): plain muted text with the chevron, a light fill on hover and while open, sized to the
 * choice it shows; the caller gives its height.
 */
export const roleBtn =
  'inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md border-0 bg-transparent pr-1.5 pl-2 text-xs font-medium text-text-muted transition-colors duration-[120ms] outline-none hover:bg-hover hover:text-text focus-ring disabled:cursor-not-allowed disabled:opacity-50 data-[state=open]:bg-hover data-[state=open]:text-text motion-reduce:transition-none'
