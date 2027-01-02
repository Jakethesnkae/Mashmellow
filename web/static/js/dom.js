// h builds an element. Strings always become text, never markup.
export function h(tag, props = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k === 'value' || k === 'checked') e[k] = v;
    else e.setAttribute(k, v === true ? '' : v);
  }
  e.append(...kids.flat(9).filter((x) => x != null && x !== false));
  return e;
}

export function svg(d) {
  const ns = 'http://www.w3.org/2000/svg', s = document.createElementNS(ns, 'svg'), p = document.createElementNS(ns, 'path');
  s.setAttribute('viewBox', '0 0 24 24');
  s.setAttribute('aria-hidden', 'true');
  p.setAttribute('d', d);
  s.append(p);
  return s;
}

let timer;
export function toast(text) {
  const t = document.getElementById('toast');
  t.textContent = text;
  clearTimeout(timer);
  timer = setTimeout(() => (t.textContent = ''), 6000);
}

// act runs something a button started and shows what went wrong, if anything.
export const act = (fn) => async (ev) => {
  const b = ev?.currentTarget instanceof HTMLButtonElement ? ev.currentTarget : null;
  if (b) b.disabled = true;
  try {
    await fn(ev);
  } catch (e) {
    toast(e.message);
  } finally {
    if (b) b.disabled = false;
  }
};

export const button = (text, fn, cls = '') => h('button', { type: 'button', class: 'btn ' + cls, onclick: act(fn) }, text);
export const chip = (text, on, fn) => h('button', { type: 'button', class: 'chip', 'aria-pressed': String(!!on), onclick: act(fn) }, text);
export const toggle = (label, on, fn) => h('button', { type: 'button', class: 'switch', role: 'switch', 'aria-checked': String(!!on), 'aria-label': label, onclick: act(fn) });

// A field is {name, label, value, type, options, hint}. Options are [value, text].
export function field(f) {
  const base = { name: f.name, id: 'f-' + f.name, autocapitalize: 'off', spellcheck: 'false' };
  if (f.type === 'check') return h('label', { class: 'check' }, f.label, h('input', { ...base, type: 'checkbox', checked: !!f.value }));
  let input;
  if (f.options) {
    input = h('select', base, f.options.map(([v, t]) => h('option', { value: v }, t)));
    input.value = f.value ?? f.options[0][0];
  } else if (f.type === 'file') input = h('input', { ...base, type: 'file', multiple: true, webkitdirectory: f.folder });
  else if (f.type === 'area') input = h('textarea', { ...base, value: f.value ?? '', placeholder: f.hint });
  else input = h('input', { ...base, type: f.type ?? 'text', value: f.value ?? '', placeholder: f.hint, autocomplete: f.autocomplete ?? 'off', inputmode: f.inputmode });
  return h('label', { class: 'field' }, f.label, input);
}

export const values = (form) => Object.fromEntries([...form.elements].filter((e) => e.name).map((e) => [e.name, e.type === 'checkbox' ? (e.checked ? '1' : '') : e.type === 'file' ? [...e.files] : e.value]));

// ask opens a dialog. save may throw, which keeps the dialog open with the
// reason. It resolves to false when the person backs out.
export function ask({ title, text, mono, fields = [], ok = 'Save', bad, save }) {
  return new Promise((done) => {
    const err = h('p', { class: 'err', role: 'alert' });
    const go = h('button', { class: 'btn main' + (bad ? ' bad' : '') }, ok);
    const form = h('form', {
      method: 'dialog',
      onsubmit: async (e) => {
        e.preventDefault();
        go.disabled = true;
        try {
          const r = await save?.(values(form));
          box.close('ok');
          done(r ?? true);
        } catch (x) {
          err.textContent = x.message;
          go.disabled = false;
        }
      },
    }, h('h2', {}, title), text && h('p', { class: 'soft' }, text), mono && h('p', { class: 'mono' }, mono), fields.map(field), err,
      h('div', { class: 'row' }, go, h('button', { type: 'button', class: 'btn', onclick: () => box.close() }, 'Cancel')));
    if (bad) go.classList.remove('main');
    const box = h('dialog', { onclose: () => { box.remove(); if (box.returnValue !== 'ok') done(false); } }, form);
    document.body.append(box);
    box.showModal();
  });
}

export const sure = (title, text, ok, save) => ask({ title, text, ok, bad: true, save });
