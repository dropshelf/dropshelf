// Package pagetheme is the look of the few pages served outside the dashboard: the instance's
// sign-in consent and error pages, and the page the CLI's loopback shows when a sign-in comes back.
// It is the dashboard's design system (web/src/index.css) in its role tokens, light and dark, with
// the logo drawn inline. Those pages load nothing (the instance's policy allows inline styles and
// nothing else), so everything is here: the dark theme follows the system, and the type is
// Instrument Sans where it is installed and the system's sans otherwise. It imports nothing, so the
// CLI can carry it.
package pagetheme

// Style is the <style> element, for a page's head.
const Style = `<style>
  :root {
    color-scheme: light;
    --background: #F8FAFC; --foreground: #0F172A; --card: #FFFFFF; --muted-foreground: #475569;
    --border: #E2E8F0; --input: #7B8AA0; --ring: #0D9488; --brand: #115E59;
    --primary: #115E59; --primary-hover: #134E5A; --primary-foreground: #FFFFFF;
    --secondary: #F1F5F9; --secondary-line: #CBD5E1; --pressed: #E2E8F0;
    --warning: #7A3E00; --warning-soft: #FEF6E7; --warning-line: #F5D08A;
    --logo-tile: var(--brand); --logo-shelf: #FFFFFF; --logo-drop: #BE9BFF;
    --shadow: 0 4px 12px -2px rgba(15,23,42,.10), 0 2px 4px -2px rgba(15,23,42,.06);
  }
  @media (prefers-color-scheme: dark) {
    :root {
      color-scheme: dark;
      --background: #0F172A; --foreground: #F1F5F9; --card: #162033; --muted-foreground: #A3B1C6;
      --border: #263347; --input: #64748B; --ring: #5EEAD4; --brand: #5EEAD4;
      --primary: #14B8A6; --primary-hover: #5EEAD4; --primary-foreground: #0F172A;
      --secondary: #1E293B; --secondary-line: #334155; --pressed: #26334A;
      --warning: #F5C77A; --warning-soft: #2A1F0B; --warning-line: #5B4214;
      --logo-shelf: #0F172A; --logo-drop: #5C2E9D;
      --shadow: none;
    }
  }
  * { box-sizing: border-box; }
  body {
    margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center;
    padding: 2rem 1rem; background: var(--background); color: var(--foreground);
    font: 14px/1.5 "Instrument Sans Variable", "Instrument Sans", ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif;
    -webkit-font-smoothing: antialiased;
  }
  main { width: 100%; max-width: 28rem; }
  .brand { display: flex; align-items: center; gap: .5rem; margin: 0 0 1rem .25rem; }
  .wordmark { font-size: 18px; font-weight: 650; letter-spacing: -0.03em; line-height: 1; }
  .card { background: var(--card); border: 1px solid var(--border); border-radius: 12px; box-shadow: var(--shadow); padding: 1.75rem; }
  h1 { font-size: 20px; line-height: 28px; font-weight: 600; letter-spacing: -0.01em; margin: 0 0 .5rem; }
  .who { color: var(--muted-foreground); margin: 0 0 1.25rem; overflow-wrap: anywhere; }
  .label { font-weight: 500; margin: 0 0 .25rem; }
  ul { margin: 0 0 1.25rem; padding-left: 1.1rem; }
  li { margin: .125rem 0; }
  .note { background: var(--warning-soft); border: 1px solid var(--warning-line); color: var(--warning); border-radius: 12px; padding: .625rem .875rem; margin: 0 0 1.25rem; }
  .muted { color: var(--muted-foreground); margin: 0; }
  a { color: var(--brand); text-underline-offset: 2px; }
  .actions { display: flex; gap: .5rem; margin-top: 1.5rem; }
  .btn {
    display: inline-flex; align-items: center; justify-content: center; height: 36px; padding: 0 .875rem;
    border: 1px solid transparent; border-radius: 8px; font: inherit; font-weight: 500; cursor: pointer;
    text-decoration: none; transition: background-color 120ms, border-color 120ms;
  }
  .btn.primary { background: var(--primary); color: var(--primary-foreground); }
  .btn.primary:hover { background: var(--primary-hover); }
  .btn.secondary { background: var(--secondary); border-color: var(--secondary-line); color: var(--foreground); }
  .btn.secondary:hover { background: var(--pressed); border-color: var(--input); }
  .btn:focus-visible, a:focus-visible { outline: 2px solid var(--ring); outline-offset: 2px; }
  @media (prefers-reduced-motion: reduce) { .btn { transition: none; } }
</style>`

// Brand is the logo and the wordmark, for the top of a page's main.
const Brand = `<div class="brand">
  <svg aria-hidden="true" viewBox="0 0 24 24" width="28" height="28">
    <rect x="2" y="2" width="20" height="20" rx="6" fill="var(--logo-tile)"/>
    <path d="M7.5 16h9" stroke="var(--logo-shelf)" stroke-width="2" stroke-linecap="round"/>
    <circle cx="12" cy="10.5" r="3" fill="var(--logo-drop)"/>
  </svg>
  <span class="wordmark">dropshelf</span>
</div>`
