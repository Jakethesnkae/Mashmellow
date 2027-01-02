import { all, call, reach, hostPath } from '../api.js';
import { h, button, ask, sure, toast } from '../dom.js';
import { hasFiles } from './hosts.js';

const size = (n) => (n < 1024 ? n + ' B' : n < 1048576 ? Math.round(n / 1024) + ' KB' : n < 1073741824 ? (n / 1048576).toFixed(1) + ' MB' : (n / 1073741824).toFixed(1) + ' GB');
const join = (dir, name) => (dir === '/' ? '' : dir) + '/' + name;

export function files(start) {
  const hosts = all('host').filter(hasFiles);
  const a = pane(hosts, () => b), b = pane(hosts, () => a);
  if (start) a.open(start);
  return [h('h1', {}, 'Files'), hosts.length ? h('div', { class: 'panes' }, a.el, b.el) : h('p', { class: 'soft' }, 'Add an SSH host first.')];
}

function pane(hosts, other) {
  const p = { host: null, dir: '', el: h('section', { class: 'stack' }) };
  let list = [], pick = null;
  const path = () => hostPath(p.host.vault, p.host.id);
  // the connection may have closed meanwhile, which can mean asking for the password again
  const again = (fn) => reach(p.host.vault, fn);
  const op = (op, file, to) => again(() => call('POST', path() + '/files', { op, path: file, to }));

  p.load = async (dir) => {
    const r = await reach(p.host.vault, () => call('GET', path() + '/files?path=' + encodeURIComponent(dir)));
    if (!r) return;
    ({ path: p.dir, files: list } = r);
    pick = null;
    draw();
  };
  p.open = (x) => { p.host = x; p.load('').catch((e) => toast(e.message)); };

  const upload = h('input', { type: 'file', multiple: true, hidden: true, onchange: async () => {
    const dir = p.dir, chosen = [...upload.files];
    upload.value = '';
    try {
      const clash = chosen.filter((f) => list.some((o) => o.name === f.name));
      if (clash.length && !(await sure('Replace ' + clash.map((f) => f.name).join(', ') + '?', 'The files on the host are overwritten.', 'Replace'))) return;
      for (const f of chosen) {
        toast('Uploading ' + f.name + '…');
        await again(() => call('PUT', path() + '/file?path=' + encodeURIComponent(join(dir, f.name)), f));
      }
      toast('Uploaded.');
      await p.load(p.dir);
    } catch (e) { toast(e.message); }
  } });

  function draw() {
    const sel = h('select', { 'aria-label': 'Host', onchange: () => p.open(hosts[sel.value]) }, h('option', { value: '', disabled: true }, 'Choose a host'), hosts.map((x, i) => h('option', { value: i }, x.data.name)));
    sel.value = p.host ? hosts.findIndex((x) => x.id === p.host.id) : '';
    if (!p.host || !p.dir) return p.el.replaceChildren(sel);
    const at = pick && join(p.dir, pick.name);
    const old = p.el.querySelector('.list'), scroll = old?.dataset.dir === p.dir ? old.scrollTop : 0;
    p.el.replaceChildren(...[sel, h('form', { onsubmit: (e) => { e.preventDefault(); p.load(e.target.elements.dir.value).catch((x) => toast(x.message)); } }, h('input', { name: 'dir', class: 'mono', 'aria-label': 'Folder', value: p.dir, autocapitalize: 'off', spellcheck: 'false' })), upload,
      h('div', { class: 'row' }, button('Up', () => p.load(p.dir + '/..')), button('Upload', () => upload.click()),
        button('New folder', async () => { if (await ask({ title: 'New folder', ok: 'Create', fields: [{ name: 'name', label: 'Name' }], save: (f) => op('mkdir', join(p.dir, f.name)) })) await p.load(p.dir); }),
        pick && !pick.dir && h('a', { class: 'btn main', href: '/api' + path() + '/file?path=' + encodeURIComponent(at), download: pick.name }, 'Download'),
        pick && !pick.dir && other().dir && button('Copy to ' + other().host.data.name, async () => {
          const o = other();
          if ((await call('GET', hostPath(o.host.vault, o.host.id) + '/files?path=' + encodeURIComponent(o.dir))).files.some((f) => f.name === pick.name) && !(await sure('Replace ' + pick.name + '?', `${o.host.data.name} already has a file with that name in ${o.dir}.`, 'Replace'))) return;
          toast('Copying ' + pick.name + '…');
          await again(() => call('POST', '/copy', { fromVault: p.host.vault, from: p.host.id, path: at, toVault: o.host.vault, to: o.host.id, dir: o.dir }));
          toast('Copied.');
          await o.load(o.dir);
        }),
        pick && button('Rename', async () => { if (await ask({ title: 'Rename', fields: [{ name: 'name', label: 'New name', value: pick.name }], save: (f) => op('rename', at, join(p.dir, f.name)) })) await p.load(p.dir); }),
        pick && button('Permissions', async () => { if (await ask({ title: 'Permissions of ' + pick.name, text: 'Now ' + pick.mode, fields: [{ name: 'mode', label: 'As numbers, such as 644 or 755', inputmode: 'numeric' }], save: (f) => op('chmod', at, f.mode) })) await p.load(p.dir); }),
        pick && button('Delete', async () => { if (await sure('Delete ' + pick.name + '?', (pick.dir ? 'The folder and everything in it are' : 'The file is') + ' deleted from ' + p.host.data.name + '. This cannot be undone.', 'Delete', () => op('delete', at))) await p.load(p.dir); }, 'bad')),
      h('div', { class: 'list', 'data-dir': p.dir }, list.map((f) => h('button', { class: 'file', 'aria-pressed': String(f === pick), onclick: () => { pick = f === pick ? null : f; draw(); }, ondblclick: () => f.dir && p.load(join(p.dir, f.name)).catch((e) => toast(e.message)) },
        h('span', {}, f.dir ? f.name + '/' : f.name), h('span', { class: 'soft small' }, f.dir ? 'Folder' : size(f.size)), h('span', { class: 'soft mono small' }, f.mode))), !list.length && h('p', { class: 'soft', style: 'padding:10px' }, 'This folder is empty.')),
      pick?.dir && button('Open ' + pick.name, () => p.load(at), 'main')].filter(Boolean));
    if (scroll) p.el.querySelector('.list').scrollTop = scroll; // picking a file must not jump to the top
  }
  draw();
  return p;
}
