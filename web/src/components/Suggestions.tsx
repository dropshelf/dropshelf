/**
 * Suggestions are the free names the server offered for a taken one: the typed name with a number
 * on the end, never a word. Each is a button that fills the field, named with the word Use so ten of
 * them do not announce as ten identical buttons.
 */
export default function Suggestions({ suggestions, onPick }: { suggestions: string[]; onPick: (slug: string) => void }) {
  if (suggestions.length === 0) return null
  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-xs">
      <span className="text-text-muted">Free instead:</span>
      {suggestions.map((s) => (
        <button key={s} type="button" aria-label={`Use ${s}`} onClick={() => onPick(s)} className="h-6 rounded-sm bg-sunken px-2 font-mono text-xs text-text shadow-[inset_0_0_0_1px_var(--line)] transition-colors duration-[120ms] hover:bg-hover focus-ring">
          {s}
        </button>
      ))}
    </div>
  )
}
