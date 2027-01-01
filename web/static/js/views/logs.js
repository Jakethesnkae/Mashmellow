import { Terminal } from '/vendor/xterm.mjs';
import { S, call } from '../api.js';
import { h, button, sure } from '../dom.js';
import { refresh } from '../app.js';

const length = (d) => { const s = Math.round((new Date(d.ended) - new Date(d.started)) / 1000); return s < 60 ? s + ' sec' : Math.round(s / 60) + ' min'; };

async function play(l) {
  const events = await call('GET', '/recordings/' + l.id);
  const box = h('div', { class: 'scroll' });
  const d = h('dialog', { style: 'width:min(1000px,calc(100vw - 28px))', onclose: () => { stop = true; term.dispose(); d.remove(); } }, h('div', { class: 'row', style: 'margin-bottom:12px' }, h('h2', { class: 'grow' }, l.data.name), button('Show all at once', () => (fast = true)), button('Close', () => d.close())), box);
  const term = new Terminal({ disableStdin: true, convertEol: false, cols: 100, rows: 28, fontSize: 13, theme: { background: '#1a1820' } });
  let stop = false, fast = false, last = 0;
  document.body.append(d);
  d.showModal();
  term.open(box);
  (async () => {
    for (const e of events) {
      const until = Date.now() + Math.min(e.at - last, 1500); // long pauses are skipped
      last = e.at;
      while (!stop && !fast && Date.now() < until) await new Promise((r) => setTimeout(r, Math.min(50, until - Date.now())));
      if (stop) return;
      term.write(Uint8Array.from(atob(e.data), (c) => c.charCodeAt(0)));
    }
  })();
}

export function logs() {
  const list = S.local.filter((i) => i.kind === 'log').sort((a, b) => b.data.started.localeCompare(a.data.started));
  return [
    h('h1', {}, 'Session logs'), h('p', { class: 'soft' }, 'Logs stay on this device. Recording is off until you turn it on for a host. It saves what the screen showed, which can include secrets.'),
    h('div', { class: 'stack' }, list.slice(0, 200).map((l) => h('div', { class: 'card row' }, h('div', { class: 'grow' }, h('strong', {}, l.data.name), h('div', { class: 'soft small' }, [new Date(l.data.started).toLocaleString(), length(l.data)].join(', '))),
      l.data.recording && button('Play', () => play(l)),
      button('Delete', () => sure('Delete this log?', 'Its recording is deleted too.', 'Delete', async () => { await call('DELETE', '/local/' + l.id); await refresh(); }), 'bad')))),
    !list.length && h('p', { class: 'soft' }, 'Nothing here yet.'),
  ];
}
