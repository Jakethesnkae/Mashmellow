import { S, all, call, canEdit, vaultPath } from '../api.js';
import { h, button, sure } from '../dom.js';
import { refresh } from '../app.js';

export function known() {
  return [
    h('h1', {}, 'Known hosts'), h('p', { class: 'soft' }, 'Mashmellow refuses to connect when a host’s key no longer matches the one saved here.'),
    h('div', { class: 'stack' }, [...all('known'), ...S.local.filter((i) => i.kind === 'known').map((i) => ({ ...i, local: true }))].map((k) => h('div', { class: 'card row' }, h('div', { class: 'grow' }, h('strong', {}, k.data.where), h('div', { class: 'mono soft' }, k.data.type + ' ' + k.data.fingerprint)),
      h('span', { class: 'soft small' }, 'Since ' + new Date(k.data.seen).toLocaleDateString()),
      (k.local || canEdit(k.v)) && button('Delete', () => sure('Forget this key?', 'Only do this if you know why the key changed. The next connection asks you to confirm the new one.', 'Forget', async () => { await call('DELETE', k.local ? '/local/' + k.id : `${vaultPath(k.vault)}/items/${k.id}`); await refresh(); }), 'bad')))),
  ];
}
