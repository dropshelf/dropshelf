/**
 * section is one section of the viewer's Settings (design-system.html, Drop settings, .ss): 18px
 * above and below, a hairline over it, 12px between its parts. The first section has no hairline and
 * starts close to the tabs.
 */
export const section = 'grid scroll-mt-2 gap-3 py-[18px] shadow-[0_-1px_0_var(--line)] outline-none first:pt-0.5 first:shadow-none'

/** sectionHead is a section's heading row: the title, and its current value at the right when it has one. */
export const sectionHead = 'flex items-baseline gap-2'

/** sectionTitle is a section's title: 13px semibold, sentence case. */
export const sectionTitle = 'text-label font-semibold'

/** sectionValue is the current value at the right of a section's heading, its key part in a <b>. */
export const sectionValue = 'ml-auto text-xs whitespace-nowrap text-text-muted tabular-nums [&_b]:font-medium [&_b]:text-text'
