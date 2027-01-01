import { S, all, call, canEdit, newId, reach, vaultOf, vaultPath } from '../api.js';
import { h, button, chip, field, values, sure, toggle, act } from '../dom.js';
import { go, refresh } from '../app.js';

const kinds = {
  local: ['Local', 'Open a port on this device that leads to something the host can reach.', 'Port on this device', 'Destination, as the host sees it', 'localhost:5432'],
  remote: ['Remote', 'Open a port on the host that leads back to something this device can reach.', 'Port on the host', 'Destination, as this device sees it', 'localhost:3000'],
  dynamic: ['Dynamic', 'A SOCKS5 proxy on this device. Apps that use it reach the network through the host.', 'Port on this device'],
};
let kind = 'local';

export function forwarding() {
  const [, text, bind, target, hint] = kinds[kind];
  const hosts = all('host').filter((x) => canEdit(x.v) && x.data.proto !== 'telnet');
  const form = h('form', { class: 'stack', onsubmit: (e) => {
    e.preventDefault();
    act(async () => {
      const f = values(form), [vault, host] = f.host.split('/');
      await call('PUT', `${vaultPath(vault)}/items/${newId()}`, { kind: 'rule', data: { ...f, host, type: kind } });
      await refresh();
    })();
  } },
    field({ name: 'name', label: 'Name' }), field({ name: 'host', label: 'Through', options: hosts.map((x) => [x.vault + '/' + x.id, x.data.name]) }),
    field({ name: 'bind', label: bind, hint: '10000', inputmode: 'numeric' }), target && field({ name: 'target', label: target, hint }), h('div', {}, h('button', { class: 'btn main' }, 'Add rule')));
  const rules = all('rule');
  return [
    h('h1', {}, 'Port forwarding'),
    h('section', { class: 'card stack' }, h('div', { class: 'row' }, Object.entries(kinds).map(([k, [name]]) => chip(name, k === kind, () => { kind = k; go('forwarding'); }))), h('p', { class: 'soft' }, text),
      hosts.length ? form : h('p', {}, 'Add an SSH host first.')),
    h('div', { class: 'stack' }, rules.map((r) => {
      const on = S.forwards.includes(r.id), path = `${vaultPath(r.vault)}/forwards/${r.id}`, host = vaultOf(r.vault).items.find((i) => i.id === r.data.host)?.data.name;
      return h('div', { class: 'card row' }, h('div', { class: 'grow' }, h('strong', {}, r.data.name), h('div', { class: 'mono soft' }, [kinds[r.data.type]?.[0], 'port ' + r.data.bind, 'through ' + host, r.data.target && 'to ' + r.data.target].filter(Boolean).join(' '))),
        h('span', { class: 'soft small' }, on ? 'Running' : 'Off'), toggle(r.data.name, on, async () => { await (on ? call('DELETE', path) : reach(r.vault, () => call('POST', path))); await refresh(); }),
        canEdit(r.v) && button('Delete', () => sure('Delete the rule ' + r.data.name + '?', 'It stops at once.', 'Delete', async () => { await call('DELETE', `${vaultPath(r.vault)}/items/${r.id}`); await refresh(); }), 'bad'));
    })),
  ];
}
