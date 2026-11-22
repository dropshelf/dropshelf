/**
 * fold is the admin tables' look and phone layout. The look is v2's .tbl (design-system.html, Lists
 * and tables): no frame, a line under each row, a hover fill and a teal fill for a selected row
 * (data-[selected]:bg-accent-soft on the row, the caller's). The phone layout (design
 * components/admin.md, On a phone): real tables with a header at any width where they fit, and under
 * 720px of the table's own width each row folds into two or three lines with no header and no
 * sideways scroll. The wrapper is the container the rule
 * measures, as the drop list's is. Each cell says what it becomes:
 *
 * - main: the first line, the row's name and its line 2, the whole width;
 * - end: one fact pinned to the first line's right (a state, an expiry);
 * - meta: the facts that follow on the next line, small and muted, side by side;
 * - hide: a column the phone leaves out (it is in the row's overlay);
 * - select: the checkbox, at the row's left, beside the first line.
 *
 * The words a header gave a number ("3 drops", "Signed in 2 days ago") are spans with onPhone: shown
 * only when the header is not.
 */
// Every class is written out whole, because Tailwind finds classes by reading the source.
export const fold = {
  // A table that may be wider than the panel scrolls sideways inside its own box.
  wrap: '@container overflow-x-auto',
  // A table that fits its width at every size has no box of its own, so its header can stick under
  // the page's header while the page scrolls.
  open: '@container',
  table: 'w-full text-left text-label @max-[720px]:block @max-[720px]:min-w-0',
  thead: 'text-xs text-text-muted @max-[720px]:hidden',
  // The header cells of v2's .tbl: meta text on the surface, the line under them drawn inside them
  // so it moves with a sticky header.
  th: 'h-9 bg-surface px-2.5 py-2 text-left text-xs font-medium whitespace-nowrap text-text-muted shadow-[inset_0_-1px_0_var(--line)]',
  // Sticks under the page's 60px header; only inside open, where the page is what scrolls.
  sticky: 'sticky top-[60px] z-10',
  tbody: '@max-[720px]:block',
  row: 'relative h-[52px] border-b border-line transition-colors duration-[120ms] hover:bg-hover @max-[720px]:flex @max-[720px]:h-auto @max-[720px]:flex-wrap @max-[720px]:items-center @max-[720px]:px-3.5 @max-[720px]:py-3',
  selectable: '@max-[720px]:pl-11',
  main: '@max-[720px]:block @max-[720px]:min-w-0 @max-[720px]:basis-full @max-[720px]:p-0 @max-[720px]:pr-28',
  end: '@max-[720px]:absolute @max-[720px]:top-3 @max-[720px]:right-3.5 @max-[720px]:p-0',
  meta: '@max-[720px]:mt-1 @max-[720px]:mr-3.5 @max-[720px]:block @max-[720px]:p-0 @max-[720px]:text-left @max-[720px]:text-xs @max-[720px]:leading-5 @max-[720px]:text-text-muted',
  hide: '@max-[720px]:hidden',
  select: '@max-[720px]:absolute @max-[720px]:top-3.5 @max-[720px]:left-3.5 @max-[720px]:block @max-[720px]:w-auto @max-[720px]:p-0',
  onPhone: 'hidden @max-[720px]:inline',
  offPhone: '@max-[720px]:hidden',
}
