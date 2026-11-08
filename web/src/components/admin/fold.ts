/**
 * fold is the admin tables' phone layout (design components/admin.md, On a phone): real tables with
 * a header at any width where they fit, and under 720px of the table's own width each row folds into
 * two or three lines with no header and no sideways scroll. The wrapper is the container the rule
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
  wrap: '@container overflow-x-auto rounded-card border bg-card',
  table: 'w-full text-left @max-[720px]:block @max-[720px]:min-w-0',
  thead: 'text-xs text-muted-foreground uppercase @max-[720px]:hidden',
  tbody: '@max-[720px]:block',
  row: 'relative h-[52px] border-t hover:bg-subtle @max-[720px]:flex @max-[720px]:h-auto @max-[720px]:flex-wrap @max-[720px]:items-center @max-[720px]:px-3.5 @max-[720px]:py-3 @max-[720px]:first:border-t-0',
  selectable: '@max-[720px]:pl-11',
  main: '@max-[720px]:block @max-[720px]:min-w-0 @max-[720px]:basis-full @max-[720px]:p-0 @max-[720px]:pr-28',
  end: '@max-[720px]:absolute @max-[720px]:top-3 @max-[720px]:right-3.5 @max-[720px]:p-0',
  meta: '@max-[720px]:mt-1 @max-[720px]:mr-3.5 @max-[720px]:block @max-[720px]:p-0 @max-[720px]:text-left @max-[720px]:text-xs @max-[720px]:leading-5 @max-[720px]:text-muted-foreground',
  hide: '@max-[720px]:hidden',
  select: '@max-[720px]:absolute @max-[720px]:top-3.5 @max-[720px]:left-3.5 @max-[720px]:block @max-[720px]:w-auto @max-[720px]:p-0',
  onPhone: 'hidden @max-[720px]:inline',
  offPhone: '@max-[720px]:hidden',
}
