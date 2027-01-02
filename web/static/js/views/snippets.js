import { S, all, call, canEdit, editable, newId, vaultPath } from '../api.js';
import { h, button, chip, ask, sure } from '../dom.js';
import { hasFiles } from './hosts.js';
import { refresh } from '../app.js';

async function edit(s) {
  const ok = await ask({
    title: s ? 'Edit snippet' : 'New snippet', fields: [{ name: 'name', label: 'Name', value: s?.data.name }, { name: 'code', label: 'Script', type: 'area', value: s?.data.code }, !s && { name: 'vault', label: 'Save in', options: editable().map((v) => [v.id, v.name]) }].filter(Boolean),
    save: (f) => call('PUT', `${vaultPath(s?.vault ?? f.vault)}/items/${s?.id ?? newId()}`, { kind: 'snippet', data: f }),
  });
  if (ok) await refresh();
}

function run(s, out) {
  const hosts = all('host').filter((i) => i.vault === s.vault && hasFiles(i)), picked = new Set();
  const draw = () => {
    const results = h('div', { class: 'stack' });
    out.replaceChildren(h('section', { class: 'card stack' }, h('h2', {}, 'Run ' + s.data.name + ' on'),
      h('pre', { class: 'mono scroll' }, s.data.code ?? ''), // someone else may have changed a shared snippet

      h('div', { class: 'row' }, hosts.map((x) => chip(x.data.name, picked.has(x.id), () => { picked.has(x.id) ? picked.delete(x.id) : picked.add(x.id); draw(); }))),
      h('div', { class: 'row' }, button(`Run on ${picked.size} ${picked.size === 1 ? 'host' : 'hosts'}`, async () => {
        results.replaceChildren(h('p', { class: 'soft' }, 'Running…'));
        try {
          const done = await call('POST', vaultPath(s.vault) + '/run', { hosts: [...picked], code: s.data.code });
          results.replaceChildren(...done.map((r) => h('div', {}, h('strong', {}, hosts.find((x) => x.id === r.host)?.data.name), ' ', h('span', { class: r.error || r.code ? 'err' : 'soft' }, r.error || 'exit code ' + r.code), h('pre', { class: 'mono scroll' }, r.output))));
        } catch (e) {
          results.replaceChildren();
          throw e;
        }
      }, 'main'), button('Close', () => out.replaceChildren())), results));
  };
  draw();
  out.scrollIntoView({ block: 'nearest' });
}

export function snippets() {
  const out = h('div'), list = all('snippet');
  return [
    h('div', { class: 'row' }, h('h1', { class: 'grow' }, 'Snippets'), button('New snippet', () => edit(), 'main')), out,
    h('div', { class: 'stack' }, list.map((s) => h('div', { class: 'card row' }, h('div', { class: 'grow' }, h('strong', {}, s.data.name), h('div', { class: 'mono soft' }, (s.data.code ?? '').split('\n')[0])),
      S.ssh && button('Run', () => run(s, out)), canEdit(s.v) && button('Edit', () => edit(s)),
      canEdit(s.v) && button('Delete', () => sure('Delete ' + s.data.name + '?', '', 'Delete', async () => { await call('DELETE', `${vaultPath(s.vault)}/items/${s.id}`); await refresh(); }), 'bad')))),
    !list.length && h('p', { class: 'soft' }, 'Save scripts you use often, then run them on many hosts at once or send them to an open terminal.'),
  ];
}
