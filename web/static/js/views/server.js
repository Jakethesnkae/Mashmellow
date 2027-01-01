import { S, call } from '../api.js';
import { h, button, ask, sure, toast } from '../dom.js';
import { refresh, signOut } from '../app.js';

async function twoStep() {
  if (S.totp) {
    if (await ask({ title: 'Turn off two-step sign-in', ok: 'Turn off', bad: true, fields: [{ name: 'code', label: 'Code from your app', inputmode: 'numeric' }], save: (f) => call('POST', '/totp', f) })) await refresh();
    return;
  }
  const t = await call('POST', '/totp', {});
  const ok = await ask({ title: 'Turn on two-step sign-in', text: 'Add this key to your authenticator app by hand, then enter the code it shows.', mono: t.secret.match(/.{1,4}/g).join(' '), ok: 'Turn on', fields: [{ name: 'code', label: 'Code from your app', inputmode: 'numeric' }], save: (f) => call('POST', '/totp', { ...f, secret: t.secret }) });
  if (ok) await refresh();
}

async function connect() {
  const ok = await ask({
    title: 'Connect a sync server', text: 'This makes an account with your name on the server and sends your vaults there, encrypted.', ok: 'Connect',
    fields: [{ name: 'server', label: 'Server address', hint: 'https://sync.example.com', inputmode: 'url' }, { name: 'invite', label: 'Setup code or invite' }, { name: 'password', label: 'Your password', type: 'password', autocomplete: 'current-password' }],
    save: (f) => call('POST', '/connect', f),
  });
  if (ok) await refresh();
}

async function backup() {
  if (S.ssh) return location.assign('/api/backup'); // the app saves it like any download
  const url = URL.createObjectURL(new Blob([JSON.stringify(await call('GET', '/backup'))], { type: 'application/json' }));
  h('a', { href: url, download: 'mashmellow-server.json' }).click();
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

export function server() {
  const line = (title, text, ...b) => h('div', { class: 'card row' }, h('div', { class: 'grow' }, h('strong', {}, title), h('div', { class: 'soft small' }, text)), b);
  const { state, msg, at } = S.sync, online = state === 'ok';
  const when = at ? 'Last synced ' + new Date(at * 1000).toLocaleTimeString() + '. ' : '';
  return [
    h('h1', {}, 'Account and sync'),
    h('div', { class: 'stack' },
      S.server ? line(S.server, online ? when + 'Your vaults are encrypted before they are sent.' : msg ?? '', state === 'signin' ? button('Sign in again', signOut, 'main') : button('Sync now', async () => { await call('POST', '/sync'); await refresh(); }))
        : line('No sync server', 'Everything is on this device only. If you lose it, your vaults are gone.', button('Connect a server', connect, 'main')),
      line('Signed in as ' + S.user, S.ssh ? 'Signing out closes your terminals and locks this device.' : 'This page forgets everything when you close or reload it.', button('Sign out', signOut)),
      line('Password', 'It encrypts your vaults. Nobody can reset it.', button('Change', async () => {
        if (await ask({ title: 'Change your password', fields: [{ name: 'old', label: 'Current password', type: 'password', autocomplete: 'current-password' }, { name: 'new', label: 'New password, 10 characters or more', type: 'password', autocomplete: 'new-password' }], save: (f) => call('POST', '/password', f) })) toast('Password changed.' + (S.server ? ' Your other devices need it at their next sync.' : ''));
      })),
      online && line('Two-step sign-in', S.totp ? 'On. New devices also need a code from your authenticator app.' : 'Off. Turn it on to ask new devices for a code from an authenticator app.', button(S.totp ? 'Turn off' : 'Turn on', twoStep)),
      online && S.admin && line('Server backup', 'One file with every account and vault, still encrypted.', button('Download', backup))),
    online && h('h2', {}, 'Your devices'),
    online && h('div', { class: 'stack' }, S.devices.map((d) => line(d.name + (d.current ? ' (this one)' : ''), 'Last seen ' + new Date(d.seen * 1000).toLocaleString(),
      !d.current && button('Sign out', () => sure('Sign out ' + d.name + '?', 'It stops syncing. What is already on it stays there, locked with your password.', 'Sign out', async () => { await call('DELETE', '/devices/' + d.id); await refresh(); }), 'bad')))),
  ];
}
