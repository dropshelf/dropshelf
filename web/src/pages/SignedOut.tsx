import { LogoMark, Wordmark } from '../components/ui/Logo'
export default function SignedOut() {
  const returnTo = typeof window === 'undefined' ? '/' : window.location.href
  return (
    <main className="mx-auto max-w-md px-4 py-24 text-center">
      {/* The display lockup: the mark and the wordmark, the heading named by the word. */}
      <h1 className="inline-flex items-center gap-3 text-2xl">
        <LogoMark size={40} />
        <Wordmark />
      </h1>
      <p className="mt-2 text-muted-foreground">Sign in to deploy and manage drops.</p>
      <a href={`/auth/login?return_to=${encodeURIComponent(returnTo)}`} className="mt-6 inline-block rounded-sm bg-primary px-4 py-2 font-medium text-primary-foreground hover:bg-primary-hover focus-ring">
        Sign in
      </a>
    </main>
  )
}
