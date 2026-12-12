// The comments widget of a drop's own address. The drop host adds this script to an HTML page a
// browser opens as a top-level document, and nothing else: it draws a button, and a panel when the
// button is pressed, and it places comments on the page with the same pin engine the dashboard's
// viewer uses. It reads and writes the drop's own comments through /_dropshelf/comments, which
// answers for the visitor's own sign-in and the drop's own visibility. Everything it draws is inside a
// closed shadow root under one host element, so a page's styles and scripts do not reach it, and its
// own styles do not reach the page.
(() => {
  'use strict';
  if (window.top !== window.self || window.__dropshelfComments) return;
  window.__dropshelfComments = true;

  const API = '/_dropshelf/comments';
  const PAGE = 200;
  const MAX_PAGES = 25;
  const SHOW = 100;
  const NARROW = 640;
  const HINT = 'Click the part you mean · Esc to stop';
  const TEST = new URLSearchParams(location.search).has('od-test');

  // The host element is styled inline and !important, which beats any rule in a page's stylesheet, and
  // `all: initial` first so nothing a page sets on an unknown element is inherited.
  const HOST_STYLE = [
    ['all', 'initial'], ['display', 'block'], ['position', 'fixed'], ['right', '16px'], ['bottom', '16px'],
    ['left', 'auto'], ['top', 'auto'], ['width', '0'], ['height', '0'], ['margin', '0'], ['padding', '0'],
    ['border', '0'], ['z-index', '2147483647'], ['opacity', '1'], ['visibility', 'visible'],
    ['transform', 'none'], ['filter', 'none'], ['clip-path', 'none'], ['pointer-events', 'auto'],
    ['overflow', 'visible'], ['contain', 'none'],
  ];

  const CSS = `
    :host { all: initial; }
    * { box-sizing: border-box; }
    .root { position: fixed; right: 16px; bottom: 16px; font: 14px/1.45 system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif; color: #1c1d21; }
    @media print { .root { display: none; } }
    button { font: inherit; color: inherit; cursor: pointer; }
    button:focus-visible, textarea:focus-visible, input:focus-visible { outline: 2px solid #0b6bcb; outline-offset: 2px; }
    .dock { position: absolute; right: 0; bottom: 0; display: flex; align-items: center; gap: 8px; }
    .launcher { display: inline-flex; align-items: center; gap: 8px; white-space: nowrap;
      padding: 9px 14px; border: 1px solid #c9ccd3; border-radius: 999px; background: #fff; box-shadow: 0 2px 10px rgba(0,0,0,.18); }
    .launcher:hover { background: #f4f5f7; }
    .dockpin { display: inline-flex; align-items: center; justify-content: center; width: 40px; height: 40px; padding: 0; border: 1px solid #c9ccd3;
      border-radius: 999px; background: #fff; color: #115e59; box-shadow: 0 2px 10px rgba(0,0,0,.18); }
    .dockpin:hover { background: #f0fbf9; }
    .dockpin[hidden], .pinbtn[hidden], .hint[hidden] { display: none; }
    .hint { position: absolute; right: 0; bottom: 52px; display: flex; align-items: center; gap: 10px; width: max-content; max-width: calc(100vw - 32px);
      padding: 6px 6px 6px 14px; border-radius: 999px; background: #1c1d21; color: #fff; box-shadow: 0 4px 16px rgba(0,0,0,.3); }
    .hint > span { min-width: 0; }
    .stop { flex: none; padding: 4px 12px; border: 0; border-radius: 999px; background: #fff; color: #1c1d21; font-size: 13px; font-weight: 600; }
    .stop:focus-visible { outline-color: #fff; }
    .pinbtn { display: inline-flex; align-items: center; gap: 6px; padding: 5px 10px; border: 1px solid #c9ccd3; border-radius: 8px; background: #fff; color: #115e59; }
    .pinbtn:hover { background: #f0fbf9; }
    .chip { display: flex; align-items: center; gap: 6px; max-width: 100%; padding: 3px 4px 3px 8px; border-radius: 8px; background: #e6f7f4; color: #0f4f4a; font-size: 13px; }
    .chip span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .chip button { flex: none; border: 0; background: transparent; padding: 0 8px; border-radius: 6px; font-size: 18px; line-height: 24px; }
    .chip button:hover { background: #cdeee8; }
    .spot { display: inline-flex; align-items: center; gap: 6px; max-width: 100%; margin: 6px 0 0; padding: 2px 8px; border: 0; border-radius: 6px; background: #e6f7f4; color: #0f4f4a; font-size: 12px; text-decoration: none; text-align: left; }
    .spot span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .spot:hover { background: #cdeee8; }
    .spot.off { background: #f1f2f5; color: #5b6070; }
    .spotnote { margin: 4px 0 0; font-size: 12px; color: #5b6070; }
    .thread:focus { outline: none; }
    .thread.active { margin: 0 -12px; padding: 10px 12px; background: #effaf7; }
    .badge { min-width: 20px; padding: 0 6px; border-radius: 999px; background: #e9eaee; text-align: center; font-size: 12px; line-height: 20px; }
    .badge.open { background: #f5a524; color: #1c1d21; font-weight: 600; }
    .panel { position: absolute; right: 0; bottom: 52px; width: min(400px, calc(100vw - 32px)); max-height: min(640px, calc(100vh - 88px));
      display: flex; flex-direction: column; border: 1px solid #c9ccd3; border-radius: 12px; background: #fff; box-shadow: 0 8px 32px rgba(0,0,0,.25); overflow: hidden; }
    .panel[hidden] { display: none; }
    header { display: flex; align-items: center; justify-content: space-between; padding: 10px 12px; border-bottom: 1px solid #e3e5ea; font-weight: 600; }
    .icon { border: 0; background: transparent; padding: 4px 8px; border-radius: 6px; font-size: 18px; line-height: 1; }
    .icon:hover { background: #eef0f3; }
    .list { flex: 1; overflow-y: auto; padding: 4px 12px; min-height: 80px; }
    .empty, .note { padding: 16px 4px; color: #5b6070; }
    .error { margin: 8px 12px; padding: 8px 10px; border-radius: 8px; background: #fdecec; color: #8a1f1f; }
    .thread { padding: 10px 0; border-bottom: 1px solid #eceef2; }
    .thread:last-child { border-bottom: 0; }
    .meta { display: flex; flex-wrap: wrap; align-items: baseline; gap: 6px; font-size: 12px; color: #5b6070; }
    .meta strong { color: #1c1d21; font-size: 13px; }
    .tag { padding: 0 6px; border-radius: 4px; background: #fdebc8; color: #6b4300; font-size: 11px; font-weight: 600; }
    .tag.done { background: #d9f2e1; color: #145c2e; }
    .text { margin: 4px 0 0; white-space: pre-wrap; overflow-wrap: anywhere; }
    .replies { margin: 6px 0 0 10px; padding-left: 10px; border-left: 2px solid #e3e5ea; }
    .reply { padding: 6px 0; }
    .actions { display: flex; gap: 4px; margin-top: 4px; }
    .link { border: 0; background: transparent; padding: 2px 6px; margin-left: -6px; border-radius: 4px; color: #0b5cad; font-size: 12px; }
    .link:hover { background: #eef4fb; text-decoration: underline; }
    .link.danger { color: #a12828; }
    .folded { width: 100%; text-align: left; border: 0; background: transparent; padding: 0; color: #5b6070; }
    form { display: flex; flex-direction: column; gap: 6px; }
    .composer { padding: 10px 12px; border-top: 1px solid #e3e5ea; background: #fafbfc; }
    .inline { margin-top: 6px; }
    textarea { width: 100%; min-height: 56px; resize: vertical; padding: 6px 8px; border: 1px solid #c9ccd3; border-radius: 8px; font: inherit; color: inherit; background: #fff; }
    .row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; }
    label { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; }
    .primary { padding: 6px 14px; border: 0; border-radius: 8px; background: #1c1d21; color: #fff; }
    .primary:disabled { opacity: .5; cursor: default; }
    .more { margin: 8px 0; }
    .notice { margin: 8px 12px; padding: 8px 10px; border-radius: 8px; background: #eef4fb; color: #0b3d75; }
  `;

  const el = (tag, attrs, ...kids) => {
    const n = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === false || v == null) continue;
      if (k === 'class') n.className = v;
      else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
      else n.setAttribute(k, v === true ? '' : v);
    }
    for (const k of kids.flat(Infinity)) if (k != null && k !== false) n.append(k);
    return n;
  };

  const SVG = 'http://www.w3.org/2000/svg';
  const pinIcon = () => {
    const svg = document.createElementNS(SVG, 'svg');
    for (const [k, v] of [['viewBox', '0 0 16 16'], ['width', '16'], ['height', '16'], ['aria-hidden', 'true'], ['focusable', 'false']]) svg.setAttribute(k, v);
    const path = document.createElementNS(SVG, 'path');
    for (const [k, v] of [['d', 'M2 2H9A5 5 0 0 1 14 7V9A5 5 0 0 1 9 14H7A5 5 0 0 1 2 9Z'], ['fill', 'none'], ['stroke', 'currentColor'], ['stroke-width', '1.6'], ['stroke-linejoin', 'round']]) path.setAttribute(k, v);
    svg.append(path);
    return svg;
  };

  const spotLabel = (a) => {
    const text = typeof a.text === 'string' ? a.text : '';
    const snippet = Array.from(text).slice(0, 40).join('') + (Array.from(text).length > 40 ? '…' : '');
    return snippet ? a.tag + ' “' + snippet + '”' : a.tag;
  };

  const sameOriginHref = (path) => {
    try {
      const u = new URL(path, location.origin);
      return u.origin === location.origin ? u.href : null;
    } catch (_) {
      return null;
    }
  };

  const when = (iso) => {
    const d = new Date(iso);
    return el('time', { datetime: iso, title: d.toLocaleString() },
      d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' }) + ' ' +
      d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }));
  };

  async function call(method, path, body) {
    const init = { method, credentials: 'same-origin', headers: { Accept: 'application/json' } };
    if (body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    const res = await fetch(path, init);
    if (res.status === 204) return null;
    let data = null;
    try { data = await res.json(); } catch (_) { /* an answer that is not JSON has no detail to show */ }
    if (!res.ok) {
      const err = new Error((data && (data.detail || data.title)) || 'The request failed (' + res.status + ').');
      err.status = res.status;
      throw err;
    }
    return data;
  }

  const host = document.createElement('dropshelf-comments');
  const shadow = host.attachShadow({ mode: TEST ? 'open' : 'closed' });
  // The style is written once and kept as one string, and a page that changes it gets that string back.
  host.style.cssText = HOST_STYLE.map(([k, v]) => k + ': ' + v + ' !important').join('; ');
  const HOST_ATTR = host.getAttribute('style');

  const state = {
    me: null, threads: [], next: '', open: false, loaded: false, error: '', busy: false, replying: null, drafts: { new: '', cr: false },
    shown: SHOW, picking: false, wasOpen: false, pin: null, notice: '', located: {}, undrawn: new Set(), spotNote: {}, active: null,
  };
  let engine = null;

  const root = el('div', { class: 'root' });
  const launcher = el('button', { class: 'launcher', type: 'button', 'aria-expanded': 'false', 'aria-controls': 'panel', onclick: () => toggle() });
  const dockPin = el('button', { class: 'dockpin', type: 'button', 'aria-label': 'Pin a comment to the page', title: 'Pin a comment to the page', hidden: true, onclick: () => startPicking() }, pinIcon());
  const panel = el('section', { class: 'panel', id: 'panel', role: 'dialog', 'aria-label': 'Comments', hidden: true });
  const stop = el('button', { class: 'stop', type: 'button', onclick: () => stopPicking() }, 'Stop');
  const hint = el('div', { class: 'hint', role: 'status', hidden: true }, el('span', {}, HINT), stop);
  root.append(panel, hint, el('div', { class: 'dock' }, dockPin, launcher));
  shadow.append(el('style', {}, CSS), root);

  function counts() {
    const open = state.threads.filter((t) => t.changeRequest && !t.resolved).length;
    return { total: state.threads.length, open };
  }

  function drawLauncher() {
    const c = counts();
    launcher.replaceChildren('Comments ', el('span', { class: 'badge' + (c.open ? ' open' : '') }, state.loaded ? String(c.open || c.total) : (state.error ? '!' : '…')));
    launcher.setAttribute('aria-expanded', String(state.open && !state.picking));
    launcher.title = c.open ? c.open + ' open change request' + (c.open === 1 ? '' : 's') : '';
    dockPin.hidden = !engine || state.picking;
  }

  function mayResolve(t) { return !!state.me && (t.author.id === state.me.id || state.me.canEdit); }
  function mayDelete(c) { return !!state.me && (c.author.id === state.me.id || state.me.admin); }

  function action(label, fn, cls) {
    return el('button', { class: 'link' + (cls ? ' ' + cls : ''), type: 'button', disabled: state.busy, onclick: fn }, label);
  }

  const here = () => (engine ? engine.path() : null);

  function pinOf(t) {
    const a = t.anchor;
    return { id: t.id, number: t.number, resolved: !!t.resolved, selector: a.selector, tag: a.tag, text: a.text || '', point: a.point || null };
  }

  function pinned() {
    const key = here();
    return key === null ? [] : state.threads.filter((t) => !t.parentId && t.anchor && t.anchor.path === key);
  }

  function pushPins() {
    if (!engine) return;
    const all = pinned();
    state.undrawn = new Set(all.slice(engine.limit).map((t) => t.id));
    engine.send({ type: 'od:pins', pins: all.slice(0, engine.limit).map(pinOf) });
  }

  function setMode(on) {
    if (engine) engine.send({ type: 'od:mode', on });
  }

  function clearPin() {
    state.pin = null;
    setMode(state.picking);
  }

  function startPicking() {
    if (!engine || state.picking) return;
    state.picking = true;
    state.wasOpen = state.open;
    state.notice = '';
    setMode(true);
    draw();
    stop.focus();
  }

  function stopPicking() {
    if (!state.picking) return;
    state.picking = false;
    setMode(false);
    state.focusNew = state.wasOpen;
    state.open = state.wasOpen;
    draw();
    if (!state.wasOpen) dockPin.focus();
  }

  function picked(anchor) {
    state.picking = false;
    state.open = true;
    state.focusNew = true;
    if (anchor && typeof anchor.path === 'string' && anchor.path === here()) {
      state.pin = anchor;
      state.notice = '';
    } else {
      state.pin = null;
      state.notice = 'The page changed, so the spot you picked was let go. Pick it again on this page.';
      setMode(false);
    }
    draw();
  }

  function navigated() {
    state.located = {};
    state.spotNote = {};
    if (state.pin) {
      state.notice = 'The page changed, so the spot you picked was let go. Pick it again on this page.';
      state.pin = null;
      setMode(state.picking);
    }
    pushPins();
    draw();
  }

  function located(results) {
    const next = {};
    for (const r of Array.isArray(results) ? results : []) next[r.id] = { found: !!r.found, visible: !!r.visible };
    if (JSON.stringify(next) === JSON.stringify(state.located)) return;
    state.located = next;
    draw();
  }

  function reveal(id) {
    const i = state.threads.findIndex((t) => t.id === id);
    if (i < 0) return;
    const t = state.threads[i];
    if (t.resolved) (state.expanded ||= new Set()).add(id);
    state.shown = Math.max(state.shown, i + 1);
    state.active = id;
    state.scrollTo = id;
    state.open = true;
    if (engine) engine.send({ type: 'od:highlight', id });
    draw();
  }

  function onEngine(m) {
    if (!m || typeof m !== 'object') return;
    if (m.type === 'od:picked') picked(m.anchor);
    else if (m.type === 'od:clicked' && typeof m.id === 'string') reveal(m.id);
    else if (m.type === 'od:located') located(m.results);
    else if (m.type === 'od:navigated') navigated();
  }

  function goToSpot(t) {
    const loc = state.located[t.id];
    let note = '';
    if (state.undrawn.has(t.id)) note = 'This page has more pins than can be drawn at once, so this one is not on the page.';
    else if (loc && !loc.found) note = 'This spot is not on the page any more. The page has changed since the comment was written.';
    else if (loc && !loc.visible) note = 'This spot is hidden on the page right now.';
    state.spotNote[t.id] = note;
    if (!note && engine) {
      state.active = t.id;
      engine.send({ type: 'od:focus', id: t.id });
      engine.send({ type: 'od:highlight', id: t.id });
      if (innerWidth < NARROW) state.open = false;
    }
    draw();
  }

  function spotOf(t) {
    const a = t.anchor;
    if (!a || typeof a.path !== 'string' || typeof a.tag !== 'string') return null;
    const label = spotLabel(a);
    if (!engine || a.path === here()) {
      const loc = state.located[t.id];
      const off = state.undrawn.has(t.id) || (loc && (!loc.found || !loc.visible));
      const btn = el('button', { class: 'spot' + (off ? ' off' : ''), type: 'button', 'aria-label': 'Show on the page: ' + label, onclick: () => goToSpot(t) },
        pinIcon(), el('span', {}, label + (loc && !loc.found ? ' · not found' : '')));
      btn.disabled = !engine;
      return [btn, state.spotNote[t.id] ? el('p', { class: 'spotnote', role: 'status' }, state.spotNote[t.id]) : null];
    }
    const href = sameOriginHref(a.path);
    const text = 'On ' + a.path;
    return href
      ? el('a', { class: 'spot', href }, pinIcon(), el('span', {}, text + ' · ' + label))
      : el('span', { class: 'spot off' }, pinIcon(), el('span', {}, text + ' · ' + label));
  }

  function chipOf() {
    const a = state.pin;
    return el('div', { class: 'chip' }, pinIcon(), el('span', {}, 'Pinned to ' + spotLabel(a)),
      el('button', { type: 'button', 'aria-label': 'Remove the selected spot', title: 'Remove the selected spot', onclick: () => { clearPin(); draw(); } }, '×'));
  }

  function composer({ placeholder, label, parentId, key, withChange }) {
    const area = el('textarea', { 'aria-label': label, placeholder, rows: 3 });
    const draft = key === 'new' ? state.drafts.new : (state.drafts[key] || '');
    area.value = draft;
    area.addEventListener('input', () => { state.drafts[key] = area.value; send.disabled = state.busy || !area.value.trim(); });
    const cr = withChange ? el('input', { type: 'checkbox' }) : null;
    if (cr) { cr.checked = state.drafts.cr; cr.addEventListener('change', () => { state.drafts.cr = cr.checked; }); }
    const send = el('button', { class: 'primary', type: 'submit' }, parentId ? 'Reply' : 'Post');
    send.disabled = state.busy || !area.value.trim();
    const pinBtn = withChange && engine
      ? el('button', { class: 'pinbtn', type: 'button', disabled: state.busy, onclick: () => startPicking() }, pinIcon(), state.pin ? 'Pin elsewhere' : 'Pin to page')
      : null;
    const form = el('form', {}, area,
      withChange && state.pin ? chipOf() : null,
      el('div', { class: 'row' }, el('span', { class: 'row' }, pinBtn, cr ? el('label', {}, cr, 'Change request') : null), send));
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      const body = area.value.trim();
      if (!body) return;
      let anchor = null;
      if (withChange && state.pin) {
        if (state.pin.path !== here()) {
          state.pin = null;
          state.notice = 'The page changed, so the spot you picked was let go. Pick it again on this page.';
          draw();
          return;
        }
        anchor = state.pin;
      }
      await run(async () => {
        await call('POST', API, parentId ? { body, parentId } : { body, changeRequest: !!(cr && cr.checked), ...(anchor ? { anchor } : {}) });
        state.drafts[key] = '';
        if (key === 'new') {
          state.drafts.cr = false;
          if (anchor) { state.pin = null; setMode(false); }
        }
        if (state.replying === key) state.replying = null;
      });
    });
    area.addEventListener('keydown', (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') form.requestSubmit();
    });
    return form;
  }

  function drawComment(c, thread, extra) {
    const reply = !!c.parentId;
    const meta = el('div', { class: 'meta' },
      thread && c.number != null ? el('strong', {}, '#' + c.number) : null,
      el('strong', {}, c.author.name || c.author.email),
      c.via ? el('span', {}, 'via ' + c.via) : null,
      when(c.createdAt),
      c.editedAt ? el('span', {}, 'edited') : null,
      thread && c.changeRequest ? el('span', { class: 'tag' + (c.resolved ? ' done' : '') }, c.resolved ? 'Resolved' : 'Change request') : null);
    const acts = [];
    if (thread && !reply) {
      acts.push(action('Reply', () => { state.replying = state.replying === c.id ? null : c.id; state.focusReply = state.replying; draw(); }));
      if (c.changeRequest && mayResolve(c)) {
        acts.push(c.resolved
          ? action('Reopen', () => run(() => call('DELETE', API + '/' + encodeURIComponent(c.id) + '/resolved')))
          : action('Resolve', () => run(() => call('PUT', API + '/' + encodeURIComponent(c.id) + '/resolved', {}))));
      }
    }
    if (mayDelete(c)) {
      acts.push(action('Delete', () => {
        if (window.confirm(reply ? 'Delete this reply?' : 'Delete this comment and its replies?')) run(() => call('DELETE', API + '/' + encodeURIComponent(c.id)));
      }, 'danger'));
    }
    return [meta, el('p', { class: 'text' }, c.body), extra, el('div', { class: 'actions' }, acts)];
  }

  function drawThread(t) {
    const attrs = { class: 'thread' + (state.active === t.id ? ' active' : ''), 'data-thread': t.id, tabindex: '-1' };
    if (t.resolved && !state.expanded?.has(t.id)) {
      const who = t.resolved.by && (t.resolved.by.name || t.resolved.by.email);
      return el('div', attrs, el('button', { class: 'folded', type: 'button', onclick: () => { (state.expanded ||= new Set()).add(t.id); draw(); } },
        el('span', { class: 'tag done' }, 'Resolved'), ' #' + t.number + ' by ' + (who || 'someone') + ' · ' + t.body.slice(0, 60) + (t.body.length > 60 ? '…' : '')));
    }
    const replies = t.replies.length ? el('div', { class: 'replies' }, t.replies.map((r) => el('div', { class: 'reply' }, drawComment(r, false)))) : null;
    const box = state.replying === t.id ? el('div', { class: 'inline' }, composer({ placeholder: 'Write a reply', label: 'Reply to #' + t.number, parentId: t.id, key: t.id })) : null;
    return el('div', attrs, drawComment(t, true, spotOf(t)), replies, box);
  }

  function draw() {
    drawLauncher();
    hint.hidden = !state.picking;
    if (!state.open || state.picking) { panel.hidden = true; return; }
    panel.hidden = false;
    const focused = shadow.activeElement;
    const keep = focused && focused.tagName === 'TEXTAREA' ? { label: focused.getAttribute('aria-label'), at: focused.selectionStart } : null;
    const scrolled = panel.querySelector('.list')?.scrollTop || 0;
    const list = el('div', { class: 'list' });
    if (!state.loaded && !state.error) list.append(el('p', { class: 'note' }, 'Loading…'));
    else if (state.loaded && !state.threads.length) list.append(el('p', { class: 'empty' }, 'No comments yet.'));
    else list.append(...state.threads.slice(0, state.shown).map(drawThread));
    if (state.threads.length > state.shown || state.next) {
      list.append(el('button', { class: 'link more', type: 'button', onclick: () => {
        if (state.threads.length > state.shown) { state.shown += SHOW; draw(); } else load(true);
      } }, 'Show more'));
    }
    if (state.next) list.append(el('p', { class: 'note' }, 'Not every comment is loaded yet, so pins from the later ones are not on the page. Show more loads them.'));
    if (engine && pinned().length > engine.limit) list.append(el('p', { class: 'note' }, 'This page has ' + pinned().length + ' pins; the first ' + engine.limit + ' are drawn.'));
    panel.replaceChildren(...[
      el('header', {}, 'Comments', el('button', { class: 'icon', type: 'button', 'aria-label': 'Close comments', onclick: () => toggle(false) }, '×')),
      state.error ? el('div', { class: 'error', role: 'alert' }, state.error) : null,
      state.notice ? el('div', { class: 'notice', role: 'status' }, state.notice) : null,
      list,
      el('div', { class: 'composer' }, composer({ placeholder: 'Add a comment', label: 'Add a comment', key: 'new', withChange: true }))].filter(Boolean));
    list.scrollTop = scrolled;
    if (state.scrollTo) {
      const target = [...panel.querySelectorAll('[data-thread]')].find((n) => n.getAttribute('data-thread') === state.scrollTo);
      state.scrollTo = null;
      if (target) { target.scrollIntoView({ block: 'nearest' }); target.focus({ preventScroll: true }); }
    } else if (state.focusReply) {
      const reply = panel.querySelector('.inline textarea');
      if (reply) reply.focus();
      state.focusReply = null;
    } else if (state.focusNew) {
      state.focusNew = false;
      const area = panel.querySelector('.composer textarea');
      if (area) { area.focus(); area.setSelectionRange(area.value.length, area.value.length); }
    } else if (keep) {
      const again = [...panel.querySelectorAll('textarea')].find((t) => t.getAttribute('aria-label') === keep.label);
      if (again) { again.focus(); again.setSelectionRange(keep.at, keep.at); }
    }
  }

  async function fetchPages(more) {
    try {
      if (!state.me) state.me = await call('GET', '/_dropshelf/me');
      let items = more ? state.threads : [];
      let cursor = more ? state.next : '';
      if (more && !cursor) return;
      for (let n = 0; n < MAX_PAGES; n++) {
        const page = await call('GET', API + '?limit=' + PAGE + (cursor ? '&cursor=' + encodeURIComponent(cursor) : ''));
        items = items.concat(page.items);
        cursor = page.nextCursor || '';
        if (!cursor) break;
      }
      state.threads = items;
      state.next = cursor;
      state.loaded = true;
      state.error = '';
    } catch (err) {
      state.error = err.message;
    }
  }

  let running = null;
  let again = false;
  function load(more) {
    if (running) { again = true; return running; }
    running = (async () => {
      let next = more;
      do {
        again = false;
        await fetchPages(next);
        next = false;
        if (state.loaded) pushPins();
        draw();
      } while (again);
    })().finally(() => { running = null; });
    return running;
  }

  // run does one write, shows what the server said when it refuses, and reloads the list either way,
  // so the panel shows what the drop now holds.
  async function run(fn) {
    if (state.busy) return;
    state.busy = true;
    state.error = '';
    draw();
    try {
      await fn();
    } catch (err) {
      state.error = err.message;
    }
    state.busy = false;
    await load(false);
  }

  function toggle(open) {
    if (state.picking) { stopPicking(); state.open = true; draw(); return; }
    state.open = open === undefined ? !state.open : open;
    if (!state.open) {
      state.active = null;
      if (engine) engine.send({ type: 'od:highlight', id: null });
    }
    draw();
    if (state.open) {
      load(false);
      const area = panel.querySelector('textarea');
      if (area && !state.replying) area.focus();
    } else {
      launcher.focus();
    }
  }

  addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    if (state.picking) {
      e.preventDefault();
      e.stopPropagation();
      stopPicking();
    } else if (state.open && e.composedPath().includes(host)) {
      toggle(false);
    }
  }, true);

  // A page that clears its body, or a script that removes unknown elements, takes the widget out of the
  // document; it goes back in, with its style as it was.
  const attach = () => {
    if (host.getAttribute('style') !== HOST_ATTR) host.setAttribute('style', HOST_ATTR);
    if (!host.isConnected) document.documentElement.append(host);
  };
  new MutationObserver(attach).observe(document.documentElement, { childList: true });
  new MutationObserver(attach).observe(host, { attributes: true, attributeFilter: ['style'] });
  attach();
  const api = window.__dropshelfPins;
  if (api && typeof api.connect === 'function') engine = api.connect(host, onEngine);
  drawLauncher();
  // The button's count is read once on load, quietly: a visitor who cannot read comments, or an
  // instance that has none to show, sees a button that opens to the reason.
  load(false);
})();
