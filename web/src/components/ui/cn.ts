/** cn joins class names, skipping the falsy ones, so a conditional class reads as one expression. */
export function cn(...parts: (string | false | null | undefined)[]): string {
  return parts.filter(Boolean).join(' ')
}
