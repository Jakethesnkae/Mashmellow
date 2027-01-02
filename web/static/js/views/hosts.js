import { S, all, call, canEdit, editable, newId, reach, hostPath, vaultPath, vaultOf } from '../api.js';
import { h, svg, act, button, chip, field, values, sure } from '../dom.js';
import { go, refresh } from '../app.js';
import { importHosts } from './import.js';

const colors = ['#f59ac0', '#7cc6f7', '#c9b3f5', '#8fd6a8', '#f2e08a', '#a8b6ff'];
const color = (g) => colors[[...(g || '')].reduce((n, c) => (n * 31 + c.codePointAt(0)) >>> 0, 0) % colors.length];
const split = (t) => (t ?? '').split(',').map((x) => x.trim()).filter(Boolean);

let q = '', group = '', tag = '';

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
    if (!found.length) list.append(h('p', { class: 'soft', style: 'grid-column:1/-1' }, items.length ? S.ssh ? 'No saved host matches. Type user@address and press Connect to add one.' : 'No saved host matches.' : 'No hosts yet. Add one, or import them from Termius or an SSH config.'));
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
      S.computer && button('Local terminal', async () => { const t = await call('POST', '/terminals', { cols: 100, rows: 30 }); await refresh(); go('terminal', t.id); }),
      button('Import', importHosts)),
    h('h1', {}, 'Hosts'),
    groups.length > 0 && h('div', { class: 'grid' }, groups.map((g) => h('button', { class: 'card row' + (g === group ? ' on' : ''), 'aria-pressed': String(g === group), onclick: () => { group = g === group ? '' : g; go('hosts'); } },
      h('span', { class: 'ico', style: 'background:' + color(g) }, svg('M3 7a2 2 0 0 1 2-2h4l2 3h8a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z')),
      h('span', {}, h('strong', {}, g), h('br'), h('span', { class: 'soft small' }, ((n) => n + (n === 1 ? ' host' : ' hosts'))(items.filter((x) => x.data.group === g).length)))))),
    group && h('div', { class: 'row' }, S.vaults.filter((v) => v.items.some((i) => i.kind === 'host' && i.data.group === group)).map((v) => button(S.vaults.length > 1 ? 'Group settings in ' + v.name : 'Group settings',
      () => edit(all('group').find((g) => g.vault === v.id && g.data.name === group) ?? { kind: 'group', vault: v.id, id: newId(), data: { name: group } })))),
    tags.length > 0 && h('div', { class: 'row' }, tags.map((t) => chip(t, t === tag, () => { tag = t === tag ? '' : t; go('hosts'); }))),
    !S.ssh && h('p', { class: 'soft' }, 'To connect to a host, use the Mashmellow app on your computer or phone. Here you manage what it syncs.'),
    list,
  ];
}

function card(x) {
  return h('div', { class: 'card host' },
    h('button', { class: 'open', onclick: () => edit(x) }, h('span', { class: 'ico', style: 'background:' + color(x.data.group) }, svg('M4 4h16v7H4zM4 13h16v7H4zM8 7.5h.01M8 16.5h.01')),
      h('span', {}, h('strong', {}, x.data.name), h('span', { class: 'soft small' }, [protocols[x.data.proto ?? ''], x.data.user, S.vaults.length > 1 && vaultOf(x.vault).name].filter(Boolean).join(', ')))),
    S.ssh && h('button', { class: 'btn', 'aria-label': 'Connect to ' + x.data.name, onclick: act(() => openTerminal(x)) }, '→'));
}

// What each way to connect has no use for.
const ssh = ['via', 'key', 'agent', 'env', 'proxy', 'port', 'user', 'password', 'forget', 'startup'];
const unused = { '': ['speed'], mosh: ['speed', 'env', 'agent'], telnet: ['speed', 'key', 'agent', 'env', 'user', 'password', 'forget', 'startup'], serial: ssh };
export const protocols = { '': 'SSH', mosh: 'Mosh', telnet: 'Telnet', serial: 'Serial' };

// edit opens the settings of a host, or of a group: those that its hosts take
// over where theirs are empty.
function edit(x) {
  document.querySelector('.panel')?.remove();
  const d = x.data, v = vaultOf(x.vault), saved = v.items.some((i) => i.id === x.id), may = canEdit(v), isHost = x.kind !== 'group';
  const pick = (kind, ...first) => [...first, ...v.items.filter((i) => i.kind === kind && i.id !== x.id).map((i) => [i.id, i.data.name])];
  const close = () => panel.remove();
  const save = async () => {
    await call('PUT', `${vaultPath(x.vault)}/items/${x.id}`, { kind: isHost ? 'host' : 'group', data: isHost ? values(form) : { ...values(form), name: d.name } });
    await refresh();
  };
  const fields = [
    isHost && { name: 'name', label: 'Label', value: d.name }, isHost && { name: 'proto', label: 'Connect with', value: d.proto, options: [['', 'SSH'], ['mosh', 'Mosh (survives a changing network)'], ['telnet', 'Telnet (not encrypted)'], ['serial', 'Serial port, on a computer']] },
    isHost && { name: 'addr', label: 'Address', value: d.addr, inputmode: 'url' }, isHost && { name: 'speed', label: 'Speed in baud', value: d.speed, hint: '115200', inputmode: 'numeric' },
    { name: 'port', label: 'Port', value: d.port, hint: '22', inputmode: 'numeric' }, { name: 'user', label: 'Username', value: d.user },
    { name: 'password', label: 'Password', type: 'password', autocomplete: 'new-password', hint: d.has_password ? 'Saved. Type to replace it' : 'Leave empty to use a key' }, d.has_password && { name: 'forget', label: 'Forget the saved password', type: 'check' },
    { name: 'key', label: 'Key', value: d.key, options: pick('key', ['', 'No key'], ['agent', 'Hardware key, or this computer’s SSH agent']) },
    isHost && { name: 'group', label: 'Group', value: d.group, hint: 'Work/Web' }, isHost && { name: 'tags', label: 'Tags, with commas', value: d.tags },
    { name: 'via', label: 'Go through (jump host)', value: d.via, options: pick('host', ['', 'Connect directly']) }, { name: 'proxy', label: 'Proxy', value: d.proxy, hint: 'socks5://name:password@address:1080' },
    { name: 'startup', label: 'Run on connect', value: d.startup, hint: 'tmux attach || tmux' }, { name: 'env', label: 'Environment, one NAME=value per line', value: d.env, type: 'area' },
    { name: 'agent', label: 'Let this host use the key (agent forwarding)', value: d.agent, type: 'check' }, { name: 'record', label: 'Record sessions', value: d.record, type: 'check' },
  ].filter(Boolean);
  const form = h('form', { class: 'in', onsubmit: (e) => { e.preventDefault(); act(save)(); } },
    !saved && isHost && editable().length > 1 && h('label', { class: 'field' }, 'Vault', (() => {
      const s = h('select', { onchange: (e) => edit({ ...x, vault: e.target.value, data: values(form) }) }, editable().map((o) => h('option', { value: o.id }, o.name)));
      s.value = x.vault;
      return s;
    })()),
    !isHost && h('p', { class: 'soft small' }, `For every host in ${d.name} where the same setting is empty.`), fields.map(field), h('button', { hidden: true }));
  const fit = () => {
    const proto = isHost ? form.elements.proto.value : '';
    for (const f of fields) form.elements[f.name].closest('label').hidden = (isHost ? unused[proto] : []).includes(f.name);
    form.elements.port.placeholder = proto === 'telnet' ? '23' : '22';
    if (isHost) form.elements.addr.placeholder = proto === 'serial' ? '/dev/ttyUSB0 or COM3' : '';
    if (isHost && proto === 'serial' && S.computer && !form.elements.addr.hasAttribute('list')) {
      form.elements.addr.setAttribute('list', 'ports');
      call('GET', '/serial').then((found) => form.append(h('datalist', { id: 'ports' }, (found ?? []).map((p) => h('option', { value: p }))))).catch(() => {});
    } else if (isHost && proto !== 'serial') form.elements.addr.removeAttribute('list');
  };
  if (isHost) form.elements.proto.addEventListener('change', fit);
  fit();
  if (!may) for (const e of form.elements) e.disabled = true;
  const title = !isHost ? 'Settings of ' + d.name : saved ? 'Host details' : 'New host';
  const panel = h('aside', { class: 'panel', 'aria-label': title },
    h('header', {}, h('h2', {}, title), h('button', { class: 'btn', onclick: close }, 'Close')), form,
    h('footer', { class: 'row' }, may && button('Save', save, 'main'),
      isHost && S.ssh && saved && button('Connect', () => openTerminal(x)), isHost && S.ssh && saved && hasFiles(x) && button('SFTP', () => go('files', x)),
      saved && may && button('Delete', () => sure(isHost ? 'Delete ' + d.name + '?' : 'Delete the settings of ' + d.name + '?', isHost ? 'Its settings and saved password are removed for everyone in this vault.' : 'The hosts stay. Those that relied on these settings no longer have them.', 'Delete', async () => {
        await call('DELETE', `${vaultPath(x.vault)}/items/${x.id}`);
        await refresh();
      }), 'bad')));
  document.querySelector('.body').append(panel);
}

export const hasFiles = (x) => !['telnet', 'serial'].includes(x.data.proto);
