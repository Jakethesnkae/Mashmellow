// The desktop window. All the work happens in the Go program it starts.
const { app, BrowserWindow, Menu, dialog, shell } = require('electron');
const { spawn } = require('node:child_process');
const path = require('node:path');

const exe = process.platform === 'win32' ? 'mashmellow.exe' : 'mashmellow';
const engine = app.isPackaged ? path.join(process.resourcesPath, 'engine', exe) : path.join(__dirname, '..', '..', 'bin', exe);
let child, url, win, quitting = false;

function start() {
  return new Promise((done, fail) => {
    child = spawn(engine, ['-child', '-data', path.join(app.getPath('userData'), 'vaults')], { stdio: ['pipe', 'pipe', 'pipe'], windowsHide: true });
    let out = '', errors = '';
    child.stdout.on('data', (b) => {
      out += b;
      const m = out.match(/is at (http:\/\/127\.0\.0\.1:\d+\/\S*)\r?\n/);
      if (m) done(m[1]);
    });
    child.stderr.on('data', (b) => (errors = (errors + b).slice(-2000)));
    child.on('error', fail);
    child.on('exit', () => {
      fail(new Error(errors || 'It stopped while starting.'));
      if (url && !quitting) {
        dialog.showErrorBox('Mashmellow stopped', errors || 'The program behind the window ended. Open Mashmellow again.');
        app.quit();
      }
    });
  });
}

function show() {
  win = new BrowserWindow({ width: 1280, height: 820, minWidth: 380, minHeight: 480, backgroundColor: '#1a1820', title: 'Mashmellow', icon: path.join(__dirname, 'build', 'icon.png'), webPreferences: { contextIsolation: true, sandbox: true, nodeIntegration: false } });
  win.webContents.setWindowOpenHandler(({ url: to }) => { if (to.startsWith('https://')) shell.openExternal(to); return { action: 'deny' }; });
  win.webContents.on('will-navigate', (e, to) => { if (new URL(to).origin !== new URL(url).origin) e.preventDefault(); });
  win.webContents.session.setPermissionRequestHandler((_, name, ok) => ok(name === 'clipboard-sanitized-write'));
  win.on('closed', () => (win = null));
  win.loadURL(url);
}

// Ctrl+W, Ctrl+R and friends belong to the shell in the terminal.
function menu() {
  const mac = process.platform === 'darwin';
  Menu.setApplicationMenu(mac ? Menu.buildFromTemplate([{ role: 'appMenu' }, { role: 'editMenu' }, { role: 'windowMenu' }]) : null);
  if (mac) return;
  app.on('web-contents-created', (_, c) => c.on('before-input-event', (e, k) => {
    if (k.type !== 'keyDown' || !k.control || !k.shift) return;
    if (k.key === 'C') { c.copy(); e.preventDefault(); }
    if (k.key === 'V') { c.paste(); e.preventDefault(); }
  }));
}

if (!app.requestSingleInstanceLock()) app.quit();
else {
  app.on('second-instance', () => { if (!win) return url && show(); if (win.isMinimized()) win.restore(); win.focus(); });
  app.on('activate', () => { if (!win && url) show(); });
  app.on('window-all-closed', () => { if (process.platform !== 'darwin') app.quit(); });
  app.on('before-quit', (e) => {
    if (quitting || !child || child.exitCode !== null) return;
    e.preventDefault(); // give recordings a moment to be saved
    quitting = true;
    const end = setTimeout(() => child.kill(), 5000);
    child.once('exit', () => { clearTimeout(end); app.quit(); });
    child.stdin.end();
  });
  menu();
  app.whenReady().then(start).then((u) => { url = u; show(); }).catch((e) => { dialog.showErrorBox('Mashmellow could not start', String(e.message)); app.quit(); });
}
