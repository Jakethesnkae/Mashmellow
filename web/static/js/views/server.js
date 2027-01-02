import { S, call } from '../api.js';
import { h, button, ask, sure, toast } from '../dom.js';
import { refresh } from '../app.js';
import { join } from './login.js';

async function twoStep() {
  if (S.totp) {
    if (await ask({ title: 'Turn off two-step sign-in', ok: 'Turn off', bad: true, fields: [{ name: 'code', label: 'Code from your app', inputmode: 'numeric' }], save: (f) => call('POST', '/totp', f) })) await refresh();
    return;
  }
  const t = await call('POST', '/totp', {});
  const ok = await ask({ title: 'Turn on two-step sign-in', text: 'Add this key to your authenticator app by hand, then enter the code it shows.', mono: t.secret.match(/.{1,4}/g).join(' '), ok: 'Turn on', fields: [{ name: 'code', label: 'Code from your app', inputmode: 'numeric' }], save: (f) => call('POST', '/totp', { ...f, secret: t.secret }) });
  if (ok) await refresh();
}

async function leave() {
  if (!S.ssh) { // the console is only a view of the server
    await call('POST', '/leave');
    return location.reload();
  }
  const ok = await ask({ title: 'Turn off sync?', text: 'Your own vaults stay on this device and on the server, and no longer follow each other. Vaults that others share with you are removed from this device.', ok: 'Turn off', bad: true, save: () => call('POST', '/leave') });
  if (ok) await refresh();
}

async function backup() {
  if (S.ssh) return location.assign('/api/backup'); // the app saves it like any download
  const url = URL.createObjectURL(new Blob([JSON.stringify(await call('GET', '/backup'))], { type: 'application/json' }));
  h('a', { href: url, download: 'mashmellow-server.json' }).click();
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

// How one of the other devices is doing, in words.
function deviceState(d) {
  const ago = Math.max(0, Date.now() / 1000 - d.seen);
  const seen = ago < 60 ? 'connected now' : 'last here ' + (ago < 3600 ? Math.round(ago / 60) + ' min ago' : ago < 86400 ? Math.round(ago / 3600) + ' h ago' : new Date(d.seen * 1000).toLocaleDateString());
  if (d.synced === 'yes') return ['yes', 'Up to date, ' + seen];
  if (d.synced === 'no') return ['no', 'Missing the latest changes, ' + seen + (ago < 60 ? '' : '. It gets them when Mashmellow is opened there')];
  return ['', seen[0].toUpperCase() + seen.slice(1) + '. Not back since the server was restarted'];
}

export function server() {
  const line = (title, text, ...b) => h('div', { class: 'card row' }, h('div', { class: 'grow' }, h('strong', {}, title), h('div', { class: 'soft small' }, text)), b);
  const { state, msg, at } = S.sync, online = state === 'ok';
  const when = at ? 'Last synced ' + new Date(at * 1000).toLocaleTimeString() + '. ' : '';
  if (!S.server) {
    return [
      h('h1', {}, 'Sync'),
      h('section', { class: 'card stack' }, h('p', {}, 'Mashmellow works without an account. Everything is saved on this device.'),
        h('p', { class: 'soft' }, 'If you want the same hosts and keys on your other devices, run your own sync server and sign in to it here. It stores everything encrypted and cannot read it.'),
        h('div', { class: 'row' }, button('Sign in', () => join('login'), 'main'), button('New account', () => join('register')))),
    ];
  }
  return [
    h('h1', {}, 'Sync'),
    h('div', { class: 'stack' },
      line(S.server, online ? when + 'Your vaults are encrypted before they are sent.' : msg ?? '', state === 'signin' ? button('Sign in again', () => join('login', { server: S.server, name: S.user }), 'main') : button('Sync now', async () => { await call('POST', '/sync'); await refresh(); })),
    ),
    online && h('h2', {}, 'Your devices'),
    online && h('p', { class: 'soft' }, ((behind) => behind ? `${behind} of ${S.devices.length} ${behind === 1 ? 'is' : 'are'} not up to date yet.` : S.devices.length === 1 ? 'Sign in on another device to see it here.' : `All ${S.devices.length} are up to date.`)(S.devices.filter((d) => d.synced !== 'yes').length)),
    online && h('div', { class: 'stack' }, S.devices.toSorted((a, b) => b.seen - a.seen).map((d) => line([h('span', { class: 'dot ' + deviceState(d)[0] }), d.name + (d.current ? ' (this one)' : '')], deviceState(d)[1],
      !d.current && button('Sign out', () => sure('Sign out ' + d.name + '?', 'It stops syncing. What is already on it stays there, so if you lost it, change the passwords and keys it had.', 'Sign out', async () => { await call('DELETE', '/devices/' + d.id); await refresh(); }), 'bad')))),
    h('h2', {}, 'Account'),
    h('div', { class: 'stack' },
      line('Signed in as ' + S.user, S.ssh ? 'You can turn off sync at any time and keep your vaults here.' : 'This page forgets everything when you close or reload it.', button(S.ssh ? 'Turn off sync' : 'Sign out', leave)),
      online && line('Password', 'It encrypts what is synced. Nobody can reset it.', button('Change', async () => {
        if (await ask({ title: 'Change your password', fields: [{ name: 'old', label: 'Current password', type: 'password', autocomplete: 'current-password' }, { name: 'new', label: 'New password, 10 characters or more', type: 'password', autocomplete: 'new-password' }], save: (f) => call('POST', '/password', f) })) toast('Password changed. Your other devices ask for it once.');
      })),
      online && line('Two-step sign-in', S.totp ? 'On. New devices also need a code from your authenticator app.' : 'Off. Turn it on to ask new devices for a code from an authenticator app.', button(S.totp ? 'Turn off' : 'Turn on', twoStep)),
      online && S.admin && line('Server backup', 'One file with every account and vault, still encrypted.', button('Download', backup))),
  ];
}
