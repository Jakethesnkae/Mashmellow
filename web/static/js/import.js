// Reads what other SSH clients and export tools write. It only parses: nothing
// in here touches the page or a vault.

const base = (p) => (p ?? '').split(/[\\/]/).pop();
const bare = (f) => f.replace(/\.(ppk|pem|key)$/i, '');
const safe = (s) => (s ?? '').replace(/[<>:"/\\|?*]/g, '_'); // how termius-exporter names key files
const where = (h) => [h.addr, h.port || '22', h.user ?? ''].join('|').toLowerCase();
const address = (host, port) => (host.includes(':') ? `[${host}]` : host) + ':' + port;

// decode copes with the files of Windows programs: regedit writes UTF-16, and
// MobaXterm and older Excel the Western code page.
export function decode(bytes) {
  bytes = new Uint8Array(bytes);
  if (bytes[0] === 0xff && bytes[1] === 0xfe) return new TextDecoder('utf-16le').decode(bytes);
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes);
  } catch {
    return new TextDecoder('windows-1252').decode(bytes);
  }
}

export function parseCsv(text) {
  text = text.replace(/^\uFEFF/, '');
  const comma = text.split('\n', 1)[0].includes(',') ? ',' : ';'; // what Excel writes in much of Europe
  const rows = [];
  let row = [], cell = '', quoted = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quoted) {
      if (c !== '"') cell += c;
      else if (text[i + 1] === '"') { cell += c; i++; } else quoted = false;
    } else if (c === '"' && !cell) quoted = true;
    else if (c === comma) { row.push(cell); cell = ''; } else if (c === '\n') { rows.push([...row, cell]); row = []; cell = ''; } else if (c !== '\r' || text[i + 1] !== '\n') cell += c;
  }
  if (cell || row.length) rows.push([...row, cell]);
  return rows;
}

// The names that Termius's template and the export tools give to each column.
const columns = {
  name: ['label', 'name'], addr: ['hostname/ip', 'hostname', 'host', 'address', 'ip'], port: ['port'], user: ['username', 'user'], password: ['password'], group: ['groups', 'group', 'folder'],
  tags: ['tags'], proto: ['protocol'], key: ['keylabel', 'ssh_key', 'key'], file: ['identityfile'], passphrase: ['keypassphrase', 'key_passphrase'], code: ['script'], proxy: ['proxyhost'], proxyKind: ['proxytype'], proxyPort: ['proxyport'], node: ['nodetype'],
};

function fromCsv(text) {
  const [head, ...rows] = parseCsv(text);
  const titles = (head ?? []).map((t) => t.trim().toLowerCase());
  const at = Object.entries(columns).map(([k, names]) => [k, names.map((n) => titles.indexOf(n)).find((i) => i >= 0)]).filter(([, i]) => i !== undefined);
  const has = (k) => at.some(([c]) => c === k);
  const items = rows.filter((r) => r.some(Boolean)).map((r) => Object.fromEntries(at.map(([k, i]) => [k, r[i] ?? ''])));
  if (has('addr')) return { hosts: items.filter((h) => h.node !== 'Container') }; // a folder in mRemoteNG
  // termius-exporter writes line breaks in scripts as the two characters \n
  if (has('name') && has('code')) return { snippets: items.map((s) => ({ name: s.name, code: s.code.replaceAll('\\n', '\n') })) };
  return {};
}

// export.json of termius-export, the most complete of them
function fromJson(text) {
  let d;
  try {
    d = JSON.parse(text);
  } catch {
    return {};
  }
  if (!d?.model_version || !Array.isArray(d.hosts)) return {};
  return {
    hosts: d.hosts.map((h) => ({
      name: h.label || h.alias, addr: h.address, port: String(h.port ?? ''), user: h.username, password: h.password, group: h.group, tags: (h.tags ?? []).join(','), agent: h.agent_forward ? '1' : '', key: h.key?.label, file: h.identity_file, proxy: h.proxy?.host, proxyKind: h.proxy?.kind, proxyPort: h.proxy?.port, proxyUser: h.proxy?.username, proxyPassword: h.proxy?.password,
      rules: (h.forwards ?? []).map((f) => ({ name: f.label || `${f.type} ${f.local_port}`, type: f.type.toLowerCase(), bind: String(f.local_port), target: f.type === 'Dynamic' ? '' : address(f.target_host, f.target_port) })),
    })),
    labels: (d.keys ?? []).map((k) => ({ file: base(k.file), name: k.label, passphrase: k.passphrase })),
  };
}

// The parts of an OpenSSH config that map to a saved host.
function fromConfig(text) {
  const out = [];
  let now = [];
  for (const line of text.split(/\r?\n/)) {
    const m = line.trim().match(/^(\w+)(?:\s*=\s*|\s+)"?(.*?)"?$/);
    if (!m) continue;
    const key = m[1].toLowerCase();
    if (key === 'match') now = [];
    else if (key === 'host') {
      now = m[2].split(/\s+/).filter((n) => !/[*?!]/.test(n)).map((name) => ({ name, addr: name }));
      out.push(...now);
    } else {
      const f = { hostname: 'addr', user: 'user', port: 'port', proxyjump: 'jump', identityfile: 'file' }[key];
      if (f) for (const o of now) o[f] ??= m[2];
      if (key === 'hostname') for (const o of now) o.addr = m[2];
    }
  }
  return { hosts: out };
}

// The [sections] of a .reg or .ini file, with their lines.
const sections = (text) => text.split(/^\[/m).slice(1).map((s) => s.split(/\r?\n/)).map(([head, ...lines]) => [head.replace(/\]\s*$/, ''), lines]);

// What regedit exports for PuTTY and KiTTY.
function fromPutty(text) {
  const hosts = [];
  for (const [head, lines] of sections(text)) {
    let [, name] = head.match(/\\Sessions\\([^\\]+)$/) ?? [];
    if (!name) continue;
    try {
      name = decodeURIComponent(name);
    } catch { /* an old code page: keep it as it is */ }
    if (name === 'Default Settings') continue;
    const v = {};
    for (const l of lines) {
      const m = l.match(/^"(.+?)"=(?:"(.*)"|dword:([0-9a-f]+))\s*$/i);
      if (m) v[m[1]] = m[3] ? String(parseInt(m[3], 16)) : m[2].replace(/\\(.)/g, '$1');
    }
    const at = (v.HostName ?? '').lastIndexOf('@');
    hosts.push({
      name, addr: v.HostName?.slice(at + 1), port: v.PortNumber, user: v.UserName || (at > 0 ? v.HostName.slice(0, at) : ''), proto: v.Protocol, file: v.PublicKeyFile, group: v.Folder, agent: v.AgentFwd === '1' ? '1' : '', proxy: +v.ProxyMethod && v.ProxyHost, proxyKind: v.ProxyMethod, proxyPort: v.ProxyPort, proxyUser: v.ProxyUsername, proxyPassword: v.ProxyPassword,
      // L8080=localhost:80,R9000=localhost:90,D1080=
      rules: (v.PortForwardings ?? '').split(',').map((f) => f.match(/^[46]?([LRD])(?:[^=]*:)?(\d+)(?:=(.*))?$/)).filter(Boolean).map(([, t, bind, target]) => ({ name: `${name} ${bind}`, type: { L: 'local', R: 'remote', D: 'dynamic' }[t], bind, target: t === 'D' ? '' : target })),
    });
  }
  return { hosts };
}

// MobaXterm: one line for each session, with its settings between % signs.
function fromMoba(text) {
  const hosts = [], protos = { 0: 'ssh', 1: 'telnet', 4: 'RDP', 5: 'VNC', 6: 'FTP', 7: 'SFTP', 8: 'serial', 11: 'the browser' };
  for (const [head, lines] of sections(text)) {
    if (!head.startsWith('Bookmarks')) continue;
    const group = (lines.find((l) => l.startsWith('SubRep='))?.slice(7) ?? '').trim().replaceAll('\\', '/');
    for (const l of lines) {
      const m = l.match(/^(.+?)\s*=\s*#\d+#(\d+%[^#]*)/);
      if (!m) continue;
      const f = m[2].split('%');
      const host = { name: m[1], group, proto: protos[f[0]] ?? 'another kind of session', addr: f[1], port: f[2], user: f[3] === '<default>' ? '' : f[3] };
      if (f[0] === '0') Object.assign(host, { jump: f[8], file: f[14], proxy: f[19] > 0 && f[20], proxyKind: f[19], proxyPort: f[21], proxyUser: f[22], agent: f[34] === '-1' ? '1' : '' });
      hosts.push(host);
    }
  }
  return { hosts };
}

// mRemoteNG's confCons.xml. Folders are nodes too, and can hand down settings.
function fromMremote(text) {
  if (/<[^>]*\sFullFileEncryption="true"/i.test(text)) return { problems: ['That mRemoteNG file is encrypted as a whole. Turn off full file encryption in mRemoteNG and save it again.'] };
  const hosts = [], above = [], plain = { amp: '&', lt: '<', gt: '>', quot: '"', apos: "'" };
  const decoded = (s) => s.replace(/&(?:#x([0-9a-f]+)|#(\d+)|(\w+));/gi, (all, hex, dec, name) => (hex || dec ? String.fromCodePoint(hex ? parseInt(hex, 16) : dec) : plain[name] ?? all));
  let locked = false;
  for (const [, body] of text.matchAll(/<Node\s([^>]*)>|<\/Node>/g)) {
    if (body === undefined) { above.pop(); continue; }
    const a = Object.fromEntries([...body.matchAll(/(\w+)="([^"]*)"/g)].map(([, k, v]) => [k, decoded(v)])), up = above.at(-1);
    for (const k of ['Username', 'Password', 'Protocol', 'Port', 'SSHTunnelConnectionName']) if (a['Inherit' + k]?.toLowerCase() === 'true' && up) a[k] = up[k];
    if (a.Type !== 'Container') {
      hosts.push({ name: a.Name, addr: a.Hostname, port: a.Port, user: a.Username, proto: a.Protocol, jump: a.SSHTunnelConnectionName, group: above.map((x) => x.Name).join('/') });
      locked ||= !!a.Password && /^(ssh|telnet)/i.test(a.Protocol);
    }
    if (!body.endsWith('/')) above.push(a);
  }
  return { hosts, problems: locked ? ['mRemoteNG encrypts its passwords, so they were left out. Type them in, or export from mRemoteNG as CSV.'] : [] };
}

// Links from "Share" in the Termius app, one per line.
const fromLinks = (text) => ({
  hosts: [...text.matchAll(/termius\.com\/host-sharing#(\S+)/g)].map(([, hash]) => {
    const p = new URLSearchParams(hash);
    return { name: p.get('label') || p.get('ip'), addr: p.get('ip'), port: p.get('port') ?? '', user: p.get('username') ?? '' };
  }),
});

// readImport takes [{name, text}] and returns hosts (with key pointing into
// keys), keys, snippets, and problems: what could not be read, in words.
export function readImport(files) {
  const out = { hosts: [], keys: [], snippets: [], problems: [] }, phrases = {}, labels = [], ppk = [], others = {}, lost = {}, kinds = [[], [], [], [], []];
  for (const { name, text } of files) {
    const file = base(name);
    if (file.endsWith('.passphrase')) phrases[file.slice(0, -11)] = text;
    else if (/^-----BEGIN [A-Z ]*PRIVATE KEY-----/m.test(text)) out.keys.push({ file, name: file.replace(/\.(pem|key)$/, '') || 'Imported key', private: text });
    else if (text.startsWith('PuTTY-User-Key-File')) {
      ppk.push(bare(file));
      out.problems.push(`${file} is a key in PuTTY's own format. Open it in PuTTYgen, choose Conversions, Export OpenSSH key, and import the new file together with the file of the hosts.`);
    } else if (/^(Windows Registry Editor|REGEDIT4)/.test(text)) kinds[4].push(fromPutty(text));
    else if (/^\[Bookmarks/m.test(text)) kinds[4].push(fromMoba(text));
    else if (/<(mrng:)?Connections\s/.test(text)) kinds[4].push(fromMremote(text));
    else if (text.trimStart().startsWith('{')) kinds[0].push(fromJson(text));
    else if (text.includes('termius.com/host-sharing#')) kinds[1].push(fromLinks(text));
    else if (/^\s*Host\s+\S/im.test(text)) kinds[3].push(fromConfig(text));
    else if (/[,;]/.test(text.split('\n', 1)[0])) kinds[2].push(fromCsv(text));
  }
  // The most complete format first. The others only add hosts it lacks, so a
  // whole export folder does not give every host several times.
  const known = new Set();
  for (const part of kinds.flat()) {
    labels.push(...(part.labels ?? []));
    out.problems.push(...(part.problems ?? []));
    out.snippets.push(...(part.snippets ?? []).filter((s) => s.name && s.code));
    const fresh = [];
    for (const h of part.hosts ?? []) {
      for (const k of ['name', 'addr', 'port', 'user']) h[k] = (h[k] ?? '').trim();
      const proto = (h.proto ?? '').trim();
      h.proto = /^(telnet|mosh)$/i.test(proto) ? proto.toLowerCase() : '';
      if (!h.addr) out.problems.push(`${h.name || 'A host without a name'} has no address.`);
      else if (!/^(|ssh[12]?|mosh|telnet)$/i.test(proto)) (others[proto] ??= []).push(h.name || h.addr);
      else if (!known.has(where(h))) fresh.push(h);
    }
    for (const h of fresh) known.add(where(h));
    out.hosts.push(...fresh);
  }
  for (const [proto, names] of Object.entries(others)) out.problems.push(`Left out, because Mashmellow does not have ${proto}: ${names.join(', ')}`);
  for (const k of out.keys) {
    const l = labels.find((x) => x.file === k.file);
    k.passphrase = l?.passphrase || phrases[k.name] || '';
    if (l?.name) k.name = l.name;
  }
  for (const h of out.hosts) {
    h.name ||= h.addr;
    if (h.proxy) {
      const kind = { 2: 'socks5', 3: 'http', socks5: 'socks5', http: 'http' }[String(h.proxyKind).toLowerCase()], who = [h.proxyUser, h.proxyPassword].filter(Boolean).map(encodeURIComponent).join(':');
      if (!kind) out.problems.push(`${h.name} connects through ${h.proxy} in a way that Mashmellow does not have. It knows SOCKS5 and HTTP proxies.`);
      h.proxy = kind ? `${kind}://${who && who + '@'}${address(h.proxy, h.proxyPort || 1080)}` : '';
    }
    const wanted = h.key || base(h.file);
    if (!wanted) continue;
    h.key = out.keys.find((k) => (h.file && bare(k.file) === bare(base(h.file))) || k.name === h.key || k.name === safe(h.key) || k.file === base(h.key));
    if (!h.key) (lost[wanted] ??= []).push(h.name);
    else h.key.passphrase ||= h.passphrase ?? '';
  }
  for (const [key, names] of Object.entries(lost)) if (!ppk.includes(bare(key))) out.problems.push(`The key ${key} is not among the files. It is for: ${names.join(', ')}`);
  return out;
}
