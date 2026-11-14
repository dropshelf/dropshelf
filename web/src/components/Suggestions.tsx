/**
 * Suggestions are the free names the server offered for a taken one: the typed name with a number
 * on the end, never a word. Each is a button that fills the field, named with the word Use so ten of
 * them do not announce as ten identical buttons.
 */
export default function Suggestions({ suggestions, onPick }: { suggestions: string[]; onPick: (slug: string) => void }) {
  if (suggestions.length === 0) return null
  return (
    <div className="mt-1 flex flex-wrap items-center gap-2 text-sm">
      <span className="text-muted-foreground">Free instead:</span>
      {suggestions.map((s) => (
        <button key={s} type="button" aria-label={`Use ${s}`} onClick={() => onPick(s)} className="rounded-md border border-input bg-card px-2 py-0.5 font-mono text-label hover:bg-subtle focus-ring">
          {s}
        </button>
      ))}
    </div>
  )
}
