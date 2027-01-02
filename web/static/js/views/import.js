import { call, editable, newId, vaultOf, vaultPath } from '../api.js';
import { ask } from '../dom.js';
import { refresh } from '../app.js';
import { decode, readImport } from '../import.js';

const count = (n, one, many = one + 's') => n && `${n} ${n === 1 ? one : many}`;

export async function importHosts() {
  const vaults = editable();
  const done = await ask({
    title: 'Import', ok: 'Import',
    text: 'Reads files from PuTTY, KiTTY, MobaXterm, mRemoteNG and Termius, SSH configs, CSV files and private keys. Termius has no export of its own: choose the folder that termius-export makes, or paste links from Share in the Termius app.',
    fields: [
      !matchMedia('(pointer:coarse)').matches && { name: 'folder', label: 'Folder', type: 'file', folder: true }, // phones cannot pick one
      { name: 'files', label: 'Files', type: 'file' },
      { name: 'text', label: 'Or paste', type: 'area', hint: 'Host web\n  HostName 10.0.0.5\n  User deploy' },
      { name: 'vault', label: 'Save in', options: vaults.map((v) => [v.id, v.name]) },
    ].filter(Boolean),
    save: async (f) => {
      const files = [...(f.folder ?? []), ...f.files].filter((x) => x.size < 2 << 20); // nothing of use is larger
      const found = readImport([...(await Promise.all(files.map(async (x) => ({ name: x.name, text: decode(await x.arrayBuffer()) })))), { name: '', text: f.text }]);
      if (!found.hosts.length && !found.keys.length && !found.snippets.length) throw new Error(found.problems[0] ?? 'There is nothing in there that Mashmellow can read.');
      return { ...(await store(f.vault, found)), secret: files.length > 0 && (found.keys.length > 0 || found.hosts.some((h) => h.password)) };
    },
  });
  if (!done) return;
  await refresh();
  const { added, kept, keyed, problems, secret } = done;
  await ask({
    title: 'Import finished', ok: 'Done',
    text: [
      `Added: ${[count(added.hosts, 'host'), count(added.keys, 'key'), count(added.snippets, 'snippet'), count(added.rules, 'forwarding rule')].filter(Boolean).join(', ') || 'nothing new'}.`,
      kept && `${count(kept, 'host')} ${kept === 1 ? 'was' : 'were'} here already and left alone.`,
      keyed && `${count(keyed, 'host')} of those got ${keyed === 1 ? 'its' : 'their'} key now.`,
      secret && 'If these files came from an export tool, delete them: they hold passwords or keys that anyone can read.',
      problems.length > 0 && 'Please check:',
    ].filter(Boolean).join(' '),
    mono: problems.join('\n'),
  });
}

async function store(vault, found) {
  const have = vaultOf(vault).items, problems = [...found.problems], added = { hosts: 0, keys: 0, snippets: 0, rules: 0 };
  // One thing that fails must not stop the rest.
  const save = async (what, kind, fn) => {
    try {
      const r = await fn();
      added[kind]++;
      return r;
    } catch (e) {
      problems.push(`${what}: ${e.message}`);
    }
  };
  const put = (id, kind, data) => call('PUT', `${vaultPath(vault)}/items/${id}`, { kind, data });
  const same = (kind, test) => have.find((i) => i.kind === kind && test(i.data));

  const keyIds = new Map();
  for (const k of found.keys) {
    const r = await save('The key ' + k.name, 'keys', () => call('POST', vaultPath(vault) + '/keys', { name: k.name, private: k.private, passphrase: k.passphrase }));
    if (r) keyIds.set(k, r.id);
    if (r && have.some((i) => i.id === r.id)) added.keys--; // the same key was here already
  }

  // Jump hosts are known by name in some formats and by address in others.
  const ids = {}, jumps = [];
  const known = (d, id) => { ids[d.name] = id; ids[d.addr] ??= id; };
  for (const i of have) if (i.kind === 'host') known(i.data, i.id);
  let kept = 0, keyed = 0;
  for (const h of found.hosts) {
    const data = { name: h.name, addr: h.addr, port: h.port, user: h.user, password: h.password ?? '', group: h.group ?? '', tags: h.tags ?? '', proto: h.proto, proxy: h.proxy || '', agent: h.agent ?? '', key: keyIds.get(h.key) ?? '' };
    const old = same('host', (d) => d.name === h.name && d.addr === h.addr && (d.port || '22') === (h.port || '22') && (d.user ?? '') === h.user);
    if (old) {
      kept++;
      if (data.key && !old.data.key) { await put(old.id, 'host', { ...old.data, key: data.key }); keyed++; }
      continue;
    }
    const id = newId();
    if (!(await save(h.name, 'hosts', () => put(id, 'host', data)))) continue;
    known(h, id);
    if (h.jump) jumps.push([h, id, data]);
    for (const r of h.rules ?? []) await save('The rule ' + r.name, 'rules', () => put(newId(), 'rule', { ...r, host: id }));
  }
  for (const [h, id, data] of jumps) {
    const via = ids[h.jump] ?? ids[h.jump.replace(/^.*@|:\d+$/g, '')]; // user@host:port
    if (via && via !== id) await put(id, 'host', { ...data, via });
    else problems.push(`${h.name} goes through ${h.jump}, which is not saved here. Set its jump host by hand.`);
  }
  for (const s of found.snippets) if (!same('snippet', (d) => d.name === s.name && d.code === s.code)) await save('The snippet ' + s.name, 'snippets', () => put(newId(), 'snippet', s));
  return { added, kept, keyed, problems };
}
