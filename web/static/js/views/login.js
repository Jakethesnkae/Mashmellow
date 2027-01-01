import { S, call } from '../api.js';
import { h, field, values, chip, ask } from '../dom.js';
import { refresh } from '../app.js';

const forms = {
  login: ['Sign in', 'Sign in to your sync server. Your hosts and keys follow.', '/login'],
  create: ['New account', 'Make an account on your sync server. The first one needs the setup code from the server’s log, later ones an invite from the admin.', '/create'],
  alone: ['Without a server', 'Keep everything on this device. You can add a sync server later.', '/create'],
};
let mode;

export function login() {
  const known = S.name; // this device already has an account
  mode ??= S.fresh ? 'create' : 'login';
  const [title, text, path] = forms[known ? 'login' : mode];
  const box = h('div', { class: 'login' });
  const err = h('p', { class: 'err', role: 'alert' });
  const code = h('div', { hidden: true }, field({ name: 'code', label: 'Code from your authenticator app', autocomplete: 'one-time-code', inputmode: 'numeric' }));
  const go = h('button', { class: 'btn main' }, known ? 'Unlock' : title);
  const fresh = mode !== 'login' && !known;
  const form = h('form', {
    onsubmit: async (e) => {
      e.preventDefault();
      go.disabled = true;
      go.textContent = 'One moment…';
      err.textContent = '';
      await new Promise((r) => setTimeout(r, 30)); // let that text show, the password work is heavy
      try {
        const f = values(form);
        if (!S.ssh) f.server = location.origin;
        await call('POST', path, f);
        await refresh();
      } catch (x) {
        if (x.extra?.need === 'code') code.hidden = false;
        err.textContent = x.message;
        go.disabled = false;
        go.textContent = known ? 'Unlock' : title;
      }
    },
  }, h('img', { src: '/icon.svg', alt: '' }), h('h1', {}, 'Mashmellow'),
    !known && h('div', { class: 'row' }, Object.entries(forms).filter(([k]) => S.ssh || k !== 'alone').map(([k, [name]]) => chip(name, k === mode, () => { mode = k; box.replaceWith(login()); }))),
    h('p', { class: 'soft' }, known ? 'Signed out. Enter the password of ' + known + '.' : text),
    !known && S.ssh && mode !== 'alone' && field({ name: 'server', label: 'Server address', hint: 'https://sync.example.com', inputmode: 'url' }),
    !known && field({ name: 'name', label: fresh ? 'Name, in lower case' : 'Name', autocomplete: 'username' }),
    field({ name: 'password', label: fresh ? 'Password, 10 characters or more' : 'Password', type: 'password', autocomplete: fresh ? 'new-password' : 'current-password' }),
    fresh && h('p', { class: 'soft small' }, 'It encrypts your vaults. Nobody can reset it, so keep it somewhere safe.'),
    mode === 'create' && !known && field({ name: 'invite', label: 'Setup code or invite' }), code, err, go,
    known && h('button', { type: 'button', class: 'btn', onclick: () => ask({
      title: 'Remove ' + known + ' from this device?', text: 'Its vaults and recordings are deleted here.' + (S.server ? ' What has synced stays on your server.' : ' There is no server with a copy, so they are gone for good.'), ok: 'Remove', bad: true,
      fields: [{ name: 'name', label: 'Type ' + known + ' to confirm' }], save: async (f) => { await call('POST', '/forget', f); location.reload(); },
    }) }, 'Use another account'));
  box.append(form);
  return box;
}
