import { S, load, call } from './api.js';
import { h, svg, act, toast } from './dom.js';
import { login, unlock, closed } from './views/login.js';
import { hosts } from './views/hosts.js';
import { keys } from './views/keys.js';
import { forwarding } from './views/forwarding.js';
import { snippets } from './views/snippets.js';
import { known } from './views/known.js';
import { logs } from './views/logs.js';
import { people } from './views/people.js';
import { server } from './views/server.js';
import { files } from './views/files.js';
import { terminal, closeTerminal } from './views/terminal.js';

const pages = {
  hosts: ['Hosts', 'M4 4h16v7H4zM4 13h16v7H4zM8 7.5h.01M8 16.5h.01', hosts],
  keys: ['Keychain', 'M14 10a4 4 0 1 0-3 3.9L13 16h2v2h2v2h3v-3l-6.3-6.3', keys],
  forwarding: ['Port forwarding', 'M4 8h13l-3-3M20 16H7l3 3', forwarding],
  snippets: ['Snippets', 'M8 6l-5 6 5 6M16 6l5 6-5 6', snippets],
  known: ['Known hosts', 'M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6zM9 12l2 2 4-4', known],
  logs: ['Session logs', 'M12 7v5l3 2M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0', logs],
  people: ['Vaults', 'M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8M2 21a7 7 0 0 1 14 0M17 4a4 4 0 0 1 0 7M19 15a6 6 0 0 1 3 6', people],
  server: ['Sync', 'M4 7c0-5 16-5 16 0v10c0 5-16 5-16 0zM4 7c0 5 16 5 16 0', server],
};

const root = document.getElementById('app');
let view = 'hosts', arg, drawn;

// go shows a page, or a terminal when view is "terminal" and arg its id.
export function go(v, a) {
  view = v;
  arg = a;
  draw();
}

export async function refresh() {
  await load();
  draw();
}

const syncText = { off: 'Sync is off', ok: 'Synced', offline: 'Offline', signin: 'Sign in to sync', error: 'Sync problem' };
// what needs SSH stays out of the browser console
const inConsole = (id) => !['forwarding', 'logs'].includes(id);

function top() {
  return h('header', { class: 'top' },
    h('div', { class: 'brand' }, h('img', { src: '/icon.svg', alt: '' }), h('span', {}, 'Mashmellow')),
    tab('Vaults', pages[view], () => go('hosts')),
    S.ssh && tab('SFTP', view === 'files', () => go('files')),
    S.terminals.toSorted((a, b) => a.started.localeCompare(b.started)).map((t) => h('div', { class: 'tab' },
      tab(t.name, view === 'terminal' && arg === t.id, () => go('terminal', t.id)),
      h('button', { class: 'x', 'aria-label': 'End the terminal on ' + t.name, onclick: act(() => closeTerminal(t)) }, '×'))),
    h('span', { style: 'flex:1' }), h('button', { class: 'sync ' + S.sync.state, onclick: () => go('server') }, syncText[S.sync.state]));
}

const tab = (text, on, fn) => h('button', { class: 'chip', 'aria-pressed': String(!!on), onclick: act(fn) }, text);

function draw() {
  document.querySelector('.panel')?.remove();
  // Only the browser console needs an account. The apps open right away.
  if (S.closed) return root.replaceChildren(closed());
  if (S.locked) return root.replaceChildren(unlock());
  if (S.error) return root.replaceChildren(h('p', { class: 'login err' }, S.error));
  if (!S.ssh && !S.server) return root.replaceChildren(login());
  if (view === 'terminal' && !S.terminals.some((t) => t.id === arg)) view = 'hosts';
  let body;
  if (view === 'terminal') body = terminal(arg);
  else if (view === 'files') body = h('main', { class: 'page' }, files(arg));
  else {
    body = h('div', { class: 'body' },
      h('nav', { class: 'side', 'aria-label': 'Vaults' }, Object.entries(pages).filter(([id]) => S.ssh || inConsole(id)).map(([id, [name, icon]]) =>
        h('button', { class: 'nav', 'aria-pressed': String(view === id), onclick: () => go(id) }, svg(icon), name))),
      h('main', { class: 'page' }, pages[view][2]()));
  }
  const at = drawn === view ? root.querySelector('.page')?.scrollTop : 0;
  root.replaceChildren(h('div', { class: 'shell' }, top(), body));
  if (at) root.querySelector('.page').scrollTop = at; // an update must not move what someone is reading
  drawn = view;
  root.querySelector('.nav[aria-pressed=true]')?.scrollIntoView({ block: 'nearest', inline: 'center' });
}

const same = () => JSON.stringify({ ...S, sync: S.sync.state, vaults: S.vaults.map((v) => ({ ...v, items: v.items.toSorted((a, b) => a.id.localeCompare(b.id)) })).sort((a, b) => a.id.localeCompare(b.id)) });

// Pick up changes from other devices, but never under someone's fingers.
const busy = () => document.querySelector('dialog, .panel') || document.activeElement?.matches('.page input, .page textarea, .page select');
async function sync() {
  if (!S.vaults || document.hidden || busy()) return;
  const before = same();
  try {
    if (view === 'server' && S.server) await call('POST', '/sync'); // this page shows how the other devices are doing
    await load();
  } catch {
    return;
  }
  if (!S.vaults) return draw();
  if (same() === before) return;
  if (view === 'files' || busy() || (view === 'terminal' && S.terminals.some((t) => t.id === arg))) root.querySelector('.top')?.replaceWith(top());
  else draw();
}
setInterval(sync, 5000);
document.addEventListener('visibilitychange', sync);

refresh().catch((e) => toast(e.message));
