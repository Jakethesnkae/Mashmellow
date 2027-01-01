import { S, call } from '../api.js';
import { h, field, values, chip, ask } from '../dom.js';
import { refresh } from '../app.js';

// What signing in to, or joining, a sync server asks for.
const server = { name: 'server', label: 'Server address', hint: 'https://sync.example.com', inputmode: 'url' };
const code = { name: 'code', label: 'Code from your authenticator app', autocomplete: 'one-time-code', inputmode: 'numeric' };
const forms = {
  login: ['Sign in', '/login', [{ name: 'name', label: 'Name', autocomplete: 'username' }, { name: 'password', label: 'Password', type: 'password', autocomplete: 'current-password' }]],
  register: ['New account', '/register', [{ name: 'invite', label: 'Setup code or invite', hint: 'The first account uses the code in the server’s log' }, { name: 'name', label: 'Name, in lower case', autocomplete: 'username' }, { name: 'password', label: 'Password, 10 characters or more', type: 'password', autocomplete: 'new-password' }]],
};
const warning = 'The password encrypts what is synced. Nobody can reset it, so keep it somewhere safe.';

// join turns on sync in an app. Given an account, it signs in to that one again.
export async function join(kind, again) {
  const [title, path, fields] = forms[kind];
  let given; // kept for a second step that only asks for the code
  const send = (f) => call('POST', path, (given = { ...again, ...given, ...f }));
  const ok = await ask({
    title: again ? 'Sign in again' : title, ok: title, text: again ? `The password of ${again.name} at ${again.server}` : kind === 'register' ? warning : 'What is on this device comes along.',
    fields: again ? fields.slice(1) : [server, ...fields],
    save: (f) => send(f).then(() => 'done', (e) => { if (e.extra?.need !== 'code') throw e; }),
  });
  if (!ok || (ok !== 'done' && !(await ask({ title: 'One more step', ok: title, fields: [code], save: send })))) return;
  await refresh();
}

function page(text, fields, ok, save, ...more) {
  const err = h('p', { class: 'err', role: 'alert' });
  const go = h('button', { class: 'btn main' }, ok);
  const form = h('form', {
    onsubmit: async (e) => {
      e.preventDefault();
      go.disabled = true;
      go.textContent = 'One moment…';
      err.textContent = '';
      await new Promise((r) => setTimeout(r, 30)); // let that text show, the password work is heavy
      try {
        await save(values(form));
        await refresh();
      } catch (x) {
        if (x.extra?.need === 'code') form.querySelector('[hidden]').hidden = false;
        err.textContent = x.message;
        go.disabled = false;
        go.textContent = ok;
      }
    },
  }, h('img', { src: '/icon.svg', alt: '' }), h('h1', {}, 'Mashmellow'), h('p', { class: 'soft' }, text), more, fields.map(field), h('div', { hidden: true }, field(code)), err, go);
  return h('div', { class: 'login' }, form);
}

// The browser console shows what is on the server, so there it is a must.
let mode;
export function login() {
  mode ??= S.fresh ? 'register' : 'login';
  const [title, path, fields] = forms[mode];
  const box = page(mode === 'login' ? 'See and edit what your devices sync.' : warning, fields, title, (f) => call('POST', path, { ...f, server: location.origin }),
    h('div', { class: 'row' }, Object.entries(forms).map(([k, [name]]) => chip(name, k === mode, () => { mode = k; box.replaceWith(login()); }))));
  return box;
}

// Files copied from another device open with the password, once.
export const unlock = () => page('These vaults came from another device. Enter the password of ' + S.user + ' once to open them here.', [{ name: 'password', label: 'Password', type: 'password', autocomplete: 'current-password' }], 'Open', (f) => call('POST', '/unlock', f));

export const closed = () => h('div', { class: 'login' }, h('div', { class: 'stack' }, h('h1', {}, 'Mashmellow'), h('p', { class: 'soft' }, 'Open it from its app, or with the whole address that the program printed.')));
