// A row says the day and not the minute (design/components/tokens.md, Words).
export const dayFormat = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })
export const day = (iso: string) => dayFormat.format(new Date(iso))
