// Package pagetheme is the look of the few pages served outside the dashboard: the instance's
// sign-in consent and error pages, and the page the CLI's loopback shows when a sign-in comes back.
// It is the dashboard's design system (web/src/index.css, v2) in its role tokens, light and dark,
// with the logo drawn inline. Those pages load nothing (the instance's policy allows inline styles and
// nothing else), so everything is here: the dark theme follows the system, and the type is
// Instrument Sans where it is installed and the system's sans otherwise. It imports nothing, so the
// CLI can carry it.
package pagetheme

// Style is the <style> element, for a page's head. The tokens are v2's (design-system.html): the
// canvas under a raised card at --e3, 12px corners, 32px buttons at 8px, the teal accent for the one
// action, a secondary on the surface with a hairline ring, and a note on a soft fill with no border.
const Style = `<style>
  :root {
    color-scheme: light;
    --canvas: #F4F5F7; --surface: #FFFFFF; --sunken: #F4F5F7; --raised: #FFFFFF;
    --text: #0B1220; --text-muted: #5A6476; --text-faint: #8A93A3;
    --line: rgba(11,18,32,.08); --line-strong: rgba(11,18,32,.14);
    --hover: rgba(11,18,32,.045); --press: rgba(11,18,32,.08);
    --accent: #0F766E; --accent-hover: #115E59; --accent-fg: #FFFFFF; --accent-text: #0F766E; --focus: #0D9488;
    --warning: #B45309; --warning-soft: #FEF5E7;
    --danger: #C2261E; --danger-soft: #FDEEEC;
    --e1: 0 1px 2px rgba(11,18,32,.06);
    --e3: 0 0 0 1px var(--line), 0 16px 40px -12px rgba(11,18,32,.24), 0 4px 12px -4px rgba(11,18,32,.08);
    --logo-tile: #0F766E; --logo-shelf: #FFFFFF; --logo-drop: #BE9BFF;
  }
  @media (prefers-color-scheme: dark) {
    :root {
      color-scheme: dark;
      --canvas: #090D14; --surface: #10151E; --sunken: #0C1119; --raised: #171D28;
      --text: #ECEFF4; --text-muted: #9AA3B3; --text-faint: #6A7385;
      --line: rgba(255,255,255,.07); --line-strong: rgba(255,255,255,.12);
      --hover: rgba(255,255,255,.045); --press: rgba(255,255,255,.08);
      --accent: #2DD4BF; --accent-hover: #5EEAD4; --accent-fg: #042420; --accent-text: #5EEAD4; --focus: #5EEAD4;
      --warning: #FBBF6A; --warning-soft: rgba(245,158,11,.13);
      --danger: #FF9B94; --danger-soft: rgba(239,68,68,.14);
      --e1: 0 1px 2px rgba(0,0,0,.3);
      --e3: 0 0 0 1px var(--line-strong), 0 20px 48px -12px rgba(0,0,0,.7);
      --logo-tile: #2DD4BF; --logo-shelf: #090D14; --logo-drop: #5C2E9D;
    }
  }
  * { box-sizing: border-box; }
  body {
    margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center;
    padding: 2rem 1rem; background: var(--canvas); color: var(--text);
    font: 400 14px/22px "Instrument Sans Variable", "Instrument Sans", ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif;
    -webkit-font-smoothing: antialiased;
  }
  main { width: 100%; max-width: 28rem; }
  .brand { display: flex; align-items: center; gap: 9px; margin: 0 0 16px 4px; }
  .wordmark { font-size: 17px; font-weight: 650; letter-spacing: -0.03em; line-height: 1; }
  .card { background: var(--raised); border-radius: 12px; box-shadow: var(--e3); padding: 20px; }
  h1 { font-size: 16px; line-height: 24px; font-weight: 600; letter-spacing: -0.008em; margin: 0 0 4px; }
  .who { color: var(--text-muted); font-size: 13px; line-height: 20px; margin: 0 0 16px; overflow-wrap: anywhere; }
  .who strong { color: var(--text); font-weight: 600; }
  .label { font-size: 13px; line-height: 20px; font-weight: 500; margin: 0 0 4px; }
  ul { margin: 0 0 16px; padding-left: 1.1rem; }
  li { margin: 2px 0; }
  .note { background: var(--warning-soft); color: var(--warning); border-radius: 12px; padding: 10px 12px; font-size: 13px; line-height: 20px; margin: 0 0 16px; overflow-wrap: anywhere; }
  /* A failure is red (design-system.html, rule-status-colour); amber is for what needs attention. */
  .note.danger { background: var(--danger-soft); color: var(--danger); }
  .muted { color: var(--text-muted); font-size: 13px; line-height: 20px; margin: 0; }
  a { color: var(--accent-text); font-weight: 500; text-underline-offset: 3px; }
  .actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 20px; }
  .btn {
    display: inline-flex; align-items: center; justify-content: center; height: 32px; padding: 0 12px;
    border: 0; border-radius: 8px; font: inherit; font-size: 13px; line-height: 20px; font-weight: 500; cursor: pointer;
    white-space: nowrap; text-decoration: none; transition: background-color 120ms, box-shadow 120ms, color 120ms;
  }
  .btn.primary { background: var(--accent); color: var(--accent-fg); box-shadow: inset 0 1px 0 rgba(255,255,255,.12), var(--e1); }
  .btn.primary:hover { background: var(--accent-hover); }
  .btn.secondary { background: var(--surface); color: var(--text); box-shadow: inset 0 0 0 1px var(--line-strong), var(--e1); }
  .btn.secondary:hover { background: var(--hover); }
  .btn.secondary:active { background: var(--press); }
  .btn:focus-visible, a:focus-visible { outline: 2px solid var(--focus); outline-offset: 2px; }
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
