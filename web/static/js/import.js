// Reads what other SSH clients and export tools write. It only parses: nothing
// in here touches the page or a vault.

const base = (p) => (p ?? '').split(/[\\/]/).pop();
const safe = (s) => (s ?? '').replace(/[<>:"/\\|?*]/g, '_'); // how termius-exporter names key files
const where = (h) => [h.addr, h.port || '22', h.user ?? ''].join('|').toLowerCase();
const address = (host, port) => (host.includes(':') ? `[${host}]` : host) + ':' + port;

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
  tags: ['tags'], proto: ['protocol'], key: ['keylabel', 'ssh_key', 'key'], file: ['identityfile'], passphrase: ['keypassphrase', 'key_passphrase'], code: ['script'], proxy: ['proxyhost'],
};

function fromCsv(text) {
  const [head, ...rows] = parseCsv(text);
  const titles = (head ?? []).map((t) => t.trim().toLowerCase());
  const at = Object.entries(columns).map(([k, names]) => [k, names.map((n) => titles.indexOf(n)).find((i) => i >= 0)]).filter(([, i]) => i !== undefined);
  const has = (k) => at.some(([c]) => c === k);
  const items = rows.filter((r) => r.some(Boolean)).map((r) => Object.fromEntries(at.map(([k, i]) => [k, r[i] ?? ''])));
  if (has('addr')) return { hosts: items };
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
      name: h.label || h.alias, addr: h.address, port: String(h.port ?? ''), user: h.username, password: h.password, group: h.group, tags: (h.tags ?? []).join(','), agent: h.agent_forward ? '1' : '', key: h.key?.label, file: h.identity_file, proxy: h.proxy?.host,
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
  const out = { hosts: [], keys: [], snippets: [], problems: [] }, phrases = {}, labels = [], kinds = [[], [], [], []];
  for (const { name, text } of files) {
    const file = base(name);
    if (file.endsWith('.passphrase')) phrases[file.slice(0, -11)] = text;
    else if (/^-----BEGIN [A-Z ]*PRIVATE KEY-----/m.test(text)) out.keys.push({ file, name: file.replace(/\.(pem|key)$/, '') || 'Imported key', private: text });
    else if (text.startsWith('PuTTY-User-Key-File')) out.problems.push(`${file} is a key in PuTTY's own format. Open it in PuTTYgen, choose Conversions, Export OpenSSH key, and import that file under Keychain.`);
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
    out.snippets.push(...(part.snippets ?? []).filter((s) => s.name && s.code));
    const fresh = [];
    for (const h of part.hosts ?? []) {
      for (const k of ['name', 'addr', 'port', 'user']) h[k] = (h[k] ?? '').trim();
      const proto = (h.proto ?? '').trim().toLowerCase();
      h.proto = proto === 'telnet' ? 'telnet' : '';
      if (!h.addr) out.problems.push(`${h.name || 'A host without a name'} has no address.`);
      else if (!['', 'ssh', 'mosh', 'telnet'].includes(proto)) out.problems.push(`${h.name || h.addr} uses ${proto}, which Mashmellow does not have.`);
      else if (!known.has(where(h))) fresh.push(h);
    }
    for (const h of fresh) known.add(where(h));
    out.hosts.push(...fresh);
  }
  for (const k of out.keys) {
    const l = labels.find((x) => x.file === k.file);
    k.passphrase = l?.passphrase || phrases[k.name] || '';
    if (l?.name) k.name = l.name;
  }
  for (const h of out.hosts) {
    h.name ||= h.addr;
    if (h.proxy) out.problems.push(`${h.name} connects through the proxy ${h.proxy}, which Mashmellow does not have.`);
    const wanted = h.key || base(h.file);
    if (!wanted) continue;
    h.key = out.keys.find((k) => (h.file && k.file === base(h.file)) || k.name === h.key || k.name === safe(h.key) || k.file === base(h.key));
    if (!h.key) out.problems.push(`${h.name} uses the key ${wanted}, which is not among the files.`);
    else h.key.passphrase ||= h.passphrase ?? '';
  }
  return out;
}
