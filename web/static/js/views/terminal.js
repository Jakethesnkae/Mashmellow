import { Terminal } from '/vendor/xterm.mjs';
import { FitAddon } from '/vendor/addon-fit.mjs';
import { S, all, call } from '../api.js';
import { h, button, chip, sure, toast } from '../dom.js';
import { go, refresh } from '../app.js';

const themes = {
  Dusk: { background: '#1a1820', foreground: '#f4f0f7', cursor: '#7cc6f7', selectionBackground: '#4d6f8a' },
  Paper: { background: '#faf9fb', foreground: '#25212c', cursor: '#1a5f96', selectionBackground: '#b9d9ef', black: '#25212c', white: '#6b6475', yellow: '#7a5d00', green: '#1d6b35', brightWhite: '#25212c', brightYellow: '#7a5d00', brightGreen: '#1d6b35' },
  'Deep water': { background: '#0d2430', foreground: '#e2f2fa', cursor: '#8ad4f5', selectionBackground: '#2f5b70' },
  Moss: { background: '#16261c', foreground: '#e6f5ea', cursor: '#9be0ae', selectionBackground: '#3d6349' },
};
const memory = { get: (k, d) => { try { return localStorage.getItem(k) ?? d; } catch { return d; } }, set: (k, v) => { try { localStorage.setItem(k, v); } catch { /* private mode */ } } };
const look = { theme: memory.get('theme', 'Dusk'), size: Number(memory.get('size', 14)) };
if (!themes[look.theme]) look.theme = 'Dusk';

const open = new Map(); // terminals this browser is attached to, by id
let split = false, everywhere = false, ctrl = false, panel = '', active, shown = [];

function attach(id) {
  if (open.has(id)) return open.get(id);
  const term = new Terminal({ fontFamily: 'ui-monospace,"Cascadia Code",Menlo,Consolas,monospace', fontSize: look.size, theme: themes[look.theme], scrollback: 10000, cursorBlink: !matchMedia('(prefers-reduced-motion: reduce)').matches });
  const fit = new FitAddon(), note = h('div', { class: 'note', role: 'status', hidden: true }), box = h('div', { style: 'height:100%' });
  const o = { id, term, fit, el: h('section', { class: 'term', onfocusin: () => (active = id) }, note, box), box, live: false, dead: false, tries: 0 };
  o.el.style.background = themes[look.theme].background;
  term.loadAddon(fit);
  const size = () => o.ws?.readyState === 1 && o.ws.send(JSON.stringify({ cols: term.cols, rows: term.rows }));
  o.send = (text) => o.ws?.readyState === 1 && o.ws.send(new TextEncoder().encode(text));
  term.onData((d) => {
    if (!o.live) return; // replies to questions in the replayed past
    if (ctrl && d.length === 1) { d = String.fromCharCode(d.toUpperCase().charCodeAt(0) & 31); setCtrl(false); }
    for (const x of everywhere ? shown : [o]) x.send(d);
  });
  term.onResize(size);
  new ResizeObserver(() => box.offsetWidth && fit.fit()).observe(box);
  const connect = () => {
    const ws = (o.ws = new WebSocket(`${location.origin.replace(/^http/, 'ws')}/api/terminals/${id}/ws`));
    ws.binaryType = 'arraybuffer';
    let first = true;
    ws.onopen = () => { o.tries = 0; note.hidden = true; size(); };
    // the host waits while the window is still drawing
    const drawn = (n) => ws.readyState === 1 && ws.send(JSON.stringify({ drawn: n }));
    ws.onmessage = (m) => {
      const b = new Uint8Array(m.data);
      if (!first) return term.write(b, () => drawn(b.length));
      first = false;
      o.live = false;
      term.reset();
      term.write(b, () => { o.live = true; drawn(b.length); });
    };
    ws.onclose = async (e) => {
      if (o.dead) return;
      if (e.code === 4000) { // it ended by itself: the shell exited or the connection was lost
        const name = S.terminals.find((t) => t.id === id)?.name;
        drop(o);
        await refresh();
        toast('The terminal on ' + name + ' has ended.');
        return;
      }
      note.textContent = 'Reconnecting…';
      note.hidden = false;
      if (++o.tries > 2) {
        await refresh().catch(() => {});
        if (S.terminals && !S.terminals.some((t) => t.id === id)) return drop(o);
      }
      setTimeout(connect, Math.min(1000 * o.tries, 10_000));
    };
  };
  connect();
  open.set(id, o);
  return o;
}

function drop(o) {
  o.dead = true;
  o.ws.close();
  o.term.dispose();
  open.delete(o.id);
}

export async function closeTerminal(t) {
  await sure('End the terminal on ' + t.name + '?', 'Whatever runs in it stops, unless it is in tmux or screen. To only step away, go to another tab.', 'End', async () => {
    await call('DELETE', '/terminals/' + t.id);
    const o = open.get(t.id);
    if (o) drop(o);
    await new Promise((r) => setTimeout(r, 300));
    await refresh();
  });
}

let ctrlKey;
function setCtrl(on) { ctrl = on; ctrlKey?.setAttribute('aria-pressed', String(on)); }

export function terminal(id) {
  const other = S.terminals.find((x) => x.id !== id);
  shown = [attach(id)];
  if (split && other) shown.push(attach(other.id));
  active = id;
  const target = () => open.get(active) ?? shown[0];
  const redraw = () => go('terminal', id);
  const show = (name) => chip(name, panel === name, () => { panel = panel === name ? '' : name; redraw(); });
  const restyle = () => { memory.set('theme', look.theme); memory.set('size', look.size); for (const o of open.values()) { o.term.options.theme = themes[look.theme]; o.el.style.background = themes[look.theme].background; o.term.options.fontSize = look.size; o.fit.fit(); } };
  const key = (label, code) => h('button', { type: 'button', onpointerdown: (e) => e.preventDefault(), onclick: () => { const o = target(); o.term.focus(); for (const x of everywhere ? shown : [o]) x.send(typeof code === 'function' ? code(x.term) : code); } }, label);
  const arrow = (c) => (term) => (term.modes.applicationCursorKeysMode ? '\x1bO' : '\x1b[') + c;
  ctrlKey = h('button', { type: 'button', 'aria-pressed': String(ctrl), onpointerdown: (e) => e.preventDefault(), onclick: () => { setCtrl(!ctrl); target().term.focus(); } }, 'ctrl');

  const side = panel && h('aside', { class: 'panel', 'aria-label': panel }, h('header', {}, h('h2', {}, panel), button('Close', () => { panel = ''; redraw(); })), h('div', { class: 'in' },
    panel === 'Snippets' ? all('snippet').map((s) => h('button', { class: 'card', onclick: () => { for (const x of everywhere ? shown : [target()]) x.send((s.data.code ?? '').replace(/\n+$/, '').replaceAll('\n', '\r') + '\r'); target().term.focus(); } }, h('strong', {}, s.data.name), h('div', { class: 'mono soft' }, s.data.code ?? ''))).concat(all('snippet').length ? [] : h('p', { class: 'soft' }, 'No snippets saved yet.'))
      : [Object.keys(themes).map((n) => h('button', { class: 'card row' + (look.theme === n ? ' on' : ''), onclick: () => { look.theme = n; restyle(); redraw(); } }, h('span', { class: 'ico', style: `background:${themes[n].background};border:2px solid ${themes[n].cursor}` }), n)),
        h('label', { class: 'field' }, 'Text size', h('input', { type: 'range', min: 10, max: 24, value: look.size, oninput: (e) => { look.size = Number(e.target.value); restyle(); } }))]));

  const view = h('div', { class: 'body', style: 'flex-direction:column' },
    h('div', { class: 'bar' }, S.terminals.length > 1 && chip('Split view', split, () => { split = !split; if (!split) everywhere = false; redraw(); }), split && other && chip('Type in both', everywhere, () => { everywhere = !everywhere; redraw(); }), show('Snippets'), show('Look')),
    h('div', { class: 'body' }, h('div', { class: 'terms' }, shown.map((o) => o.el)), side),
    h('div', { class: 'bar keys' }, key('esc', '\x1b'), key('tab', '\t'), ctrlKey, key('↑', arrow('A')), key('↓', arrow('B')), key('←', arrow('D')), key('→', arrow('C')), ['|', '/', '-', '~'].map((c) => key(c, c)), key('^C', '\x03')));
  queueMicrotask(() => {
    for (const o of shown) { if (!o.term.element) o.term.open(o.box); o.fit.fit(); }
    shown[0].term.focus();
  });
  return view;
}
