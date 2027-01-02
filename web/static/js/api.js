import { ask } from './dom.js';

// S mirrors what this device knows. In the apps the answers come from the
// program on the device. In the browser console they come from the same code,
// compiled into the page: the server only ever sees encrypted vaults.
export const S = {};
let inPage = false;

async function startConsole() {
  await import('/wasm_exec.js');
  const go = new Go();
  const res = await fetch('/app.wasm.gz');
  if (!res.ok) throw new Error('The console is missing from this server. Build it with make server.');
  const wasm = new Response(res.body.pipeThrough(new DecompressionStream('gzip')), { headers: { 'Content-Type': 'application/wasm' } });
  const ready = new Promise((r) => (globalThis.mashmellowReady = r));
  const { instance } = await WebAssembly.instantiateStreaming(wasm, go.importObject);
  go.run(instance);
  await ready;
  inPage = true;
}

async function send(method, path, data) {
  if (inPage) {
    const [status, text] = await globalThis.mashmellow(method, '/api' + path, data === undefined ? '' : JSON.stringify(data));
    return { status, out: JSON.parse(text) };
  }
  let res;
  try {
    res = await fetch('/api' + path, { method, body: data === undefined ? undefined : data instanceof Blob ? data : JSON.stringify(data) });
  } catch {
    throw new Error('Mashmellow has stopped. Close this window and open it again.');
  }
  return { status: res.status, out: await res.json().catch(() => ({})) };
}

export async function call(method, path, data) {
  const { status, out } = await send(method, path, data);
  if (status === 200) return out;
  if (out.extra?.closed) location.reload();
  throw Object.assign(new Error(out.error ?? 'Something went wrong (' + status + ').'), { extra: out.extra ?? {} });
}

let asked = 0, shown = 0;
export async function load() {
  const turn = ++asked;
  let s = await call('GET', '/state');
  if (s.console) {
    await startConsole();
    s = await call('GET', '/state');
  }
  if (inPage && !s.server) s.fresh = (await (await fetch('/v1/hello')).json()).setup;
  if (turn < shown) return; // a newer answer was faster
  shown = turn;
  for (const k of Object.keys(S)) delete S[k];
  Object.assign(S, s);
}

export const vaultPath = (v) => '/vaults/' + v;
export const hostPath = (v, h) => `/vaults/${v}/hosts/${h}`;
export const canEdit = (v) => v && v.role !== 'view';
// editable is where new things can go. The first is the default.
export function editable() {
  const v = S.vaults.filter(canEdit);
  if (!v.length) throw new Error('There is no vault you can change. Add one under Vaults.');
  return v;
}
export const vaultOf = (id) => S.vaults.find((v) => v.id === id);

// all lists items of a kind over every vault, each with its vault attached.
export const all = (kind) => S.vaults.flatMap((v) => v.items.filter((i) => i.kind === kind).map((i) => ({ ...i, vault: v.id, ...{ v } })))
  .sort((a, b) => (a.data.name ?? '').localeCompare(b.data.name ?? ''));

export const newId = () => [...crypto.getRandomValues(new Uint8Array(12))].map((b) => b.toString(16).padStart(2, '0')).join('');

// reach repeats fn until the host's fingerprint is confirmed and its password
// given, or the person backs out (then it returns undefined).
export async function reach(vault, fn) {
  for (;;) {
    try {
      return await fn();
    } catch (e) {
      const x = e.extra ?? {};
      let ok;
      if (x.need === 'trust') {
        ok = await ask({
          title: 'Is this the right host?', text: `First connection to ${x.where}. Check that this fingerprint matches the host's own:`, mono: x.fingerprint, ok: 'Trust and connect',
          save: () => call('POST', vaultPath(vault) + '/trust', { where: x.where, fingerprint: x.fingerprint }),
        });
      } else if (x.need === 'password') {
        const name = vaultOf(vault)?.items.find((i) => i.id === x.host)?.data.name ?? 'the host';
        ok = await ask({
          title: 'Password for ' + name, text: e.message + ' The password you enter here is used once and not saved.', ok: 'Connect', fields: [{ name: 'password', label: 'Password', type: 'password' }],
          save: (f) => call('POST', hostPath(vault, x.host) + '/connect', f).catch((y) => { if (y.extra?.need !== 'trust') throw y; }),
        });
      } else throw e;
      if (!ok) return undefined;
    }
  }
}
