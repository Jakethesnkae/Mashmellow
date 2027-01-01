import { S, all, call, canEdit, vaultPath } from '../api.js';
import { h, button, ask, sure, toast } from '../dom.js';
import { refresh } from '../app.js';

const vaults = () => ({ name: 'vault', label: 'Save in', options: S.vaults.filter(canEdit).map((v) => [v.id, v.name]) });
const add = async (o) => { if (await ask({ ...o, save: ({ vault, ...f }) => call('POST', vaultPath(vault) + '/keys', f) })) await refresh(); };

export function keys() {
  const list = all('key');
  return [
    h('div', { class: 'row' }, h('h1', { class: 'grow' }, 'Keychain'),
      button('Generate key', () => add({ title: 'Generate a key', ok: 'Generate', fields: [{ name: 'name', label: 'Name' }, { name: 'type', label: 'Type', options: [['ed25519', 'ED25519 (best for most hosts)'], ['ecdsa', 'ECDSA P-256'], ['rsa', 'RSA 4096 (for old hosts)']] }, vaults()] }), 'main'),
      button('Import key', () => add({ title: 'Import a key', ok: 'Import', fields: [{ name: 'name', label: 'Name' }, { name: 'private', label: 'Private key', type: 'area', hint: '-----BEGIN OPENSSH PRIVATE KEY-----' }, { name: 'passphrase', label: 'Passphrase, if it has one', type: 'password' }, { name: 'cert', label: 'Certificate, if you use one', type: 'area' }, vaults()] }))),
    h('p', { class: 'soft' }, 'Keys are encrypted on your device before they sync. Your server cannot read them.'),
    h('div', { class: 'stack' }, list.map((k) => h('div', { class: 'card row' },
      h('div', { class: 'grow' }, h('strong', {}, k.data.name), k.data.cert && h('span', { class: 'soft small' }, ' with certificate'), h('div', { class: 'mono soft' }, k.data.fingerprint)),
      button('Copy public key', () => copy(k.data.public)),
      canEdit(k.v) && button('Delete', () => sure('Delete the key ' + k.data.name + '?', 'It cannot be recovered. Hosts that use it must be changed first.', 'Delete', async () => { await call('DELETE', `${vaultPath(k.vault)}/items/${k.id}`); await refresh(); }), 'bad')))),
    !list.length && h('p', { class: 'soft' }, 'No keys yet.'),
  ];
}

async function copy(text) {
  try {
    await navigator.clipboard.writeText(text);
    return toast('Public key copied. Add it to ~/.ssh/authorized_keys on the host.');
  } catch { /* not allowed here, so show it to copy by hand */ }
  return ask({ title: 'Public key', mono: text, text: 'Add this line to ~/.ssh/authorized_keys on the host.', ok: 'Done' });
}
