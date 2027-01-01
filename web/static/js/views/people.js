import { S, call, vaultPath } from '../api.js';
import { h, button, ask, sure, toast } from '../dom.js';
import { refresh } from '../app.js';

const roles = [['owner', 'Owner'], ['edit', 'Can edit'], ['view', 'Can use, not change']];
const roleName = (r) => roles.find(([k]) => k === r)[1];
const then = (fn) => async (...a) => { const r = await fn(...a); await refresh(); return r; };

export function people() {
  return [
    h('div', { class: 'row' }, h('h1', { class: 'grow' }, 'Vaults'), button('New vault', () => ask({ title: 'New vault', fields: [{ name: 'name', label: 'Name' }], ok: 'Create', save: then((f) => call('POST', '/vaults', f)) }), 'main')),
    S.vaults.map((v) => h('section', { class: 'card stack' },
      h('div', { class: 'row' }, h('h2', { class: 'grow' }, v.name),
        v.role === 'owner' && S.people.some((n) => !v.members[n]) && button('Add person', () => ask({ title: 'Share ' + v.name, text: 'They need an account on your server first. Everyone you add can read the passwords and keys in this vault, because their device needs them to connect.', ok: 'Share', fields: [{ name: 'name', label: 'Person', options: S.people.filter((n) => !v.members[n]).map((n) => [n, n]) }, { name: 'role', label: 'They can', value: 'view', options: roles }], save: then((f) => call('PUT', `${vaultPath(v.id)}/members/${encodeURIComponent(f.name)}`, { role: f.role })) })),
        v.role === 'owner' && button('Delete vault', () => sure('Delete ' + v.name + '?', 'Every host, key, snippet, log and recording in it is deleted for everyone. This cannot be undone.', 'Delete vault', then(() => call('DELETE', vaultPath(v.id)))), 'bad')),
      !S.server ? h('p', { class: 'soft small' }, 'Only on this device. Turn on sync to share it.') : Object.entries(v.members).sort().map(([name, role]) => h('div', { class: 'row' }, h('span', { class: 'grow' }, name === S.user ? name + ' (you)' : name),
        v.role === 'owner' ? (() => { const s = h('select', { style: 'width:auto', 'aria-label': 'Role of ' + name, onchange: () => then(() => call('PUT', `${vaultPath(v.id)}/members/${name}`, { role: s.value }))().catch((e) => { s.value = role; toast(e.message); }) }, roles.map(([k, t]) => h('option', { value: k }, t))); s.value = role; return s; })() : h('span', { class: 'soft' }, roleName(role)),
        (v.role === 'owner' || name === S.user) && Object.keys(v.members).length > 1 && button(name === S.user ? 'Leave' : 'Remove', () => sure(name === S.user ? 'Leave ' + v.name + '?' : `Remove ${name} from ${v.name}?`, 'Their device deletes the vault when it next syncs. Change any passwords and keys they should no longer know.', name === S.user ? 'Leave' : 'Remove', then(() => call('DELETE', `${vaultPath(v.id)}/members/${name}`))), 'bad'))))),
    S.admin && h('section', { class: 'card stack' },
      h('div', { class: 'row' }, h('h2', { class: 'grow' }, 'Accounts on your server'), button('Invite someone', invite)),
      S.people.toSorted().map((name) => h('div', { class: 'row' }, h('span', { class: 'grow' }, name), name === S.user ? h('span', { class: 'soft' }, 'Admin') : button('Delete', () => sure('Delete the account ' + name + '?', 'Vaults that only they can open are deleted with it. This cannot be undone.', 'Delete', then(() => call('DELETE', '/accounts/' + name))), 'bad')))),
  ];
}

async function invite() {
  const { code } = await call('POST', '/invites');
  await ask({ title: 'Invite code', text: 'Send this to one person. They choose New account in the app and enter it with the address ' + S.server + '. It works once, for 7 days.', mono: code, ok: 'Done' });
}
