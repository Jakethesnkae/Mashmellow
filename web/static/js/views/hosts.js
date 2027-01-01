import { S, all, call, canEdit, newId, reach, hostPath, vaultPath, vaultOf } from '../api.js';
import { h, svg, act, button, chip, field, values, ask, sure, toast } from '../dom.js';
import { go, refresh } from '../app.js';

const colors = ['#f59ac0', '#7cc6f7', '#c9b3f5', '#8fd6a8', '#f2e08a', '#a8b6ff'];
const color = (g) => colors[[...(g || '')].reduce((n, c) => (n * 31 + c.codePointAt(0)) >>> 0, 0) % colors.length];
const split = (t) => (t ?? '').split(',').map((x) => x.trim()).filter(Boolean);

let q = '', group = '', tag = '';
const editable = () => S.vaults.filter(canEdit);

export async function openTerminal(x) {
  const t = await reach(x.vault, () => call('POST', hostPath(x.vault, x.id) + '/terminals', { cols: 100, rows: 30 }));
  if (!t) return;
  await refresh();
  go('terminal', t.id);
}

export function hosts() {
  const list = h('div', { class: 'grid' }), items = all('host');
  const fill = () => {
    const words = q.toLowerCase().replace(/^ssh\s+/, '');
    const found = items.filter((x) => (!group || x.data.group === group) && (!tag || split(x.data.tags).includes(tag)) && [x.data.name, x.data.addr, x.data.user, x.data.tags, x.data.group].join(' ').toLowerCase().includes(words));
    list.replaceChildren(...found.map(card));
    if (!found.length) list.append(h('p', { class: 'soft' }, items.length ? S.ssh ? 'No saved host matches. Type user@address and press Connect to add one.' : 'No saved host matches.' : 'No hosts yet. Add one, or import your SSH config.'));
    return found;
  };
  const quick = async () => {
    if (!S.ssh) return;
    const m = q.trim().match(/^(?:ssh\s+)?([^\s@]+)@(\[[^\]]+\]|[^\s:]+)(?:(?::|\s+-p\s*)(\d+))?$/);
    if (!m) {
      const first = q.trim() && fill()[0];
      if (!first) throw new Error('Type user@address, or part of a saved host’s name.');
      return openTerminal(first);
    }
    const same = items.find((x) => x.data.user === m[1] && x.data.addr === m[2] && (x.data.port || '22') === (m[3] || '22'));
    if (same) return openTerminal(same);
    const v = editable()[0], id = newId();
    await call('PUT', `${vaultPath(v.id)}/items/${id}`, { kind: 'host', data: { name: m[2], addr: m[2], user: m[1], port: m[3] ?? '' } });
    q = '';
    await refresh();
    return openTerminal({ vault: v.id, id });
  };
  const groups = [...new Set(items.map((x) => x.data.group).filter(Boolean))].sort();
  const tags = [...new Set(items.flatMap((x) => split(x.data.tags)))].sort();
  if (!groups.includes(group)) group = '';
  if (!tags.includes(tag)) tag = '';
  fill();
  return [
    h('form', { class: 'row', onsubmit: (e) => { e.preventDefault(); act(quick)(); } },
      h('input', { class: 'grow', style: 'width:auto', 'aria-label': 'Find a host or connect', placeholder: S.ssh ? 'Find a host, or type user@address' : 'Find a host', value: q, autocapitalize: 'off', spellcheck: 'false', oninput: (e) => { q = e.target.value; fill(); } }),
      S.ssh && h('button', { class: 'btn main' }, 'Connect'),
      button('New host', () => edit({ vault: editable()[0].id, id: newId(), data: { group } })),
      button('Import', importConfig)),
    h('h1', {}, 'Hosts'),
    groups.length > 0 && h('div', { class: 'grid' }, groups.map((g) => h('button', { class: 'card row' + (g === group ? ' on' : ''), 'aria-pressed': String(g === group), onclick: () => { group = g === group ? '' : g; go('hosts'); } },
      h('span', { class: 'ico', style: 'background:' + color(g) }, svg('M3 7a2 2 0 0 1 2-2h4l2 3h8a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z')),
      h('span', {}, h('strong', {}, g), h('br'), h('span', { class: 'soft small' }, ((n) => n + (n === 1 ? ' host' : ' hosts'))(items.filter((x) => x.data.group === g).length)))))),
    tags.length > 0 && h('div', { class: 'row' }, tags.map((t) => chip(t, t === tag, () => { tag = t === tag ? '' : t; go('hosts'); }))),
    !S.ssh && h('p', { class: 'soft' }, 'To connect to a host, use the Mashmellow app on your computer or phone. Here you manage what it syncs.'),
    list,
  ];
}

function card(x) {
  return h('div', { class: 'card host' },
    h('button', { class: 'open', onclick: () => edit(x) }, h('span', { class: 'ico', style: 'background:' + color(x.data.group) }, svg('M4 4h16v7H4zM4 13h16v7H4zM8 7.5h.01M8 16.5h.01')),
      h('span', {}, h('strong', {}, x.data.name), h('span', { class: 'soft small' }, [x.data.proto === 'telnet' ? 'Telnet' : 'SSH', x.data.user, S.vaults.length > 1 && vaultOf(x.vault).name].filter(Boolean).join(', ')))),
    S.ssh && h('button', { class: 'btn', 'aria-label': 'Connect to ' + x.data.name, onclick: act(() => openTerminal(x)) }, '→'));
}

function edit(x) {
  document.querySelector('.panel')?.remove();
  const d = x.data, v = vaultOf(x.vault), saved = v.items.some((i) => i.id === x.id), may = canEdit(v);
  const pick = (kind, none) => [['', none], ...v.items.filter((i) => i.kind === kind && i.id !== x.id).map((i) => [i.id, i.data.name])];
  const close = () => panel.remove();
  const save = async () => {
    await call('PUT', `${vaultPath(x.vault)}/items/${x.id}`, { kind: 'host', data: values(form) });
    await refresh();
  };
  const form = h('form', { class: 'in', onsubmit: (e) => { e.preventDefault(); act(save)(); } },
    !saved && editable().length > 1 && h('label', { class: 'field' }, 'Vault', (() => {
      const s = h('select', { onchange: (e) => edit({ ...x, vault: e.target.value, data: values(form) }) }, editable().map((o) => h('option', { value: o.id }, o.name)));
      s.value = x.vault;
      return s;
    })()),
    [{ name: 'name', label: 'Label', value: d.name }, { name: 'addr', label: 'Address', value: d.addr, inputmode: 'url' }, { name: 'port', label: 'Port', value: d.port, hint: '22', inputmode: 'numeric' }, { name: 'user', label: 'Username', value: d.user },
      { name: 'password', label: 'Password', type: 'password', autocomplete: 'new-password', hint: d.has_password ? 'Saved. Type to replace it' : 'Leave empty to use a key' }, d.has_password && { name: 'forget', label: 'Forget the saved password', type: 'check' },
      { name: 'key', label: 'Key', value: d.key, options: pick('key', 'No key') }, { name: 'group', label: 'Group', value: d.group }, { name: 'tags', label: 'Tags, with commas', value: d.tags },
      { name: 'proto', label: 'Connect with', value: d.proto, options: [['', 'SSH'], ['telnet', 'Telnet (not encrypted)']] }, { name: 'via', label: 'Go through (jump host)', value: d.via, options: pick('host', 'Connect directly') },
      { name: 'startup', label: 'Run on connect', value: d.startup, hint: 'tmux attach || tmux' }, { name: 'env', label: 'Environment, one NAME=value per line', value: d.env, type: 'area' },
      { name: 'agent', label: 'Let this host use the key (agent forwarding)', value: d.agent, type: 'check' }, { name: 'record', label: 'Record sessions', value: d.record, type: 'check' }].filter(Boolean).map(field),
    h('button', { hidden: true }));
  if (!may) for (const e of form.elements) e.disabled = true;
  const panel = h('aside', { class: 'panel', 'aria-label': 'Host details' },
    h('header', {}, h('h2', {}, saved ? 'Host details' : 'New host'), h('button', { class: 'btn', onclick: close }, 'Close')), form,
    h('footer', { class: 'row' }, may && button('Save', save, 'main'),
      S.ssh && saved && button('Connect', () => openTerminal(x)), S.ssh && saved && d.proto !== 'telnet' && button('SFTP', () => go('files', x)),
      saved && may && button('Delete', () => sure('Delete ' + d.name + '?', 'Its settings and saved password are removed for everyone in this vault.', 'Delete', async () => {
        await call('DELETE', `${vaultPath(x.vault)}/items/${x.id}`);
        await refresh();
      }), 'bad')));
  document.querySelector('.body').append(panel);
}

// parseConfig reads the parts of an OpenSSH config that map to a saved host.
export function parseConfig(text) {
  const out = [];
  let now = [];
  for (const line of text.split(/\r?\n/)) {
    const m = line.trim().match(/^(\w+)(?:\s*=\s*|\s+)"?(.*?)"?$/);
    if (!m || line.trim().startsWith('#')) continue;
    const key = m[1].toLowerCase();
    if (key === 'match') now = [];
    else if (key === 'host') {
      now = m[2].split(/\s+/).filter((n) => !/[*?!]/.test(n)).map((name) => ({ name, addr: name }));
      out.push(...now);
    } else {
      const f = { hostname: 'addr', user: 'user', port: 'port', proxyjump: 'jump' }[key];
      if (f) for (const o of now) o[f] = m[2];
    }
  }
  return out;
}

async function importConfig() {
  const vaults = editable();
  const n = await ask({
    title: 'Import hosts', text: 'Paste your SSH config, usually the file ~/.ssh/config. Keys are added separately in the Keychain.', ok: 'Import',
    fields: [{ name: 'text', label: 'SSH config', type: 'area', hint: 'Host web\n  HostName 10.0.0.5\n  User deploy' }, { name: 'vault', label: 'Save in', options: vaults.map((v) => [v.id, v.name]) }],
    save: async (f) => {
      const found = parseConfig(f.text);
      if (!found.length) throw new Error('No hosts found in that text.');
      const have = vaultOf(f.vault).items.filter((i) => i.kind === 'host');
      const ids = Object.fromEntries(have.map((i) => [i.data.name, i.id]));
      const fresh = found.filter((o) => !ids[o.name]);
      for (const o of fresh) ids[o.name] = newId();
      const put = (o, via) => call('PUT', `${vaultPath(f.vault)}/items/${ids[o.name]}`, { kind: 'host', data: { name: o.name, addr: o.addr, user: o.user ?? '', port: o.port ?? '', via: via ?? '' } });
      for (const o of fresh) await put(o);
      for (const o of fresh) if (ids[o.jump] && o.jump !== o.name) await put(o, ids[o.jump]);
      return { n: fresh.length };
    },
  });
  if (!n) return;
  await refresh();
  toast(n.n + (n.n === 1 ? ' host' : ' hosts') + ' imported. Hosts that were already here were left alone.');
}
