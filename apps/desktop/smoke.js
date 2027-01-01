// Starts the packaged app and checks that it answers, then that closing it
// leaves nothing behind: node smoke.js <program> [arguments]
const { spawn } = require('node:child_process');
const os = require('node:os'), fs = require('node:fs'), path = require('node:path');

const home = fs.mkdtempSync(path.join(os.tmpdir(), 'mashmellow-'));
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
const state = () => fetch('http://127.0.0.1:47615/api/state').then((r) => r.json()).catch(() => null);

(async () => {
  const app = spawn(process.argv[2], [...process.argv.slice(3), '--user-data-dir=' + home], { stdio: 'inherit' });
  let s;
  for (let i = 0; i < 60 && !s; i++) { await wait(1000); s = await state(); }
  if (!s?.ssh || !s.setup) throw new Error('the app did not start: ' + JSON.stringify(s));
  await wait(3000); // the window has loaded by now, and must not have crashed
  if (app.exitCode !== null) throw new Error('the app ended by itself');
  app.kill('SIGKILL'); // the worst case: the engine has to notice by itself
  for (let i = 0; i < 20; i++) { await wait(500); if (!(await state())) { console.log('started, answered and stopped'); process.exit(0); } }
  throw new Error('the engine is still running without its window');
})().catch((e) => { console.error(e.message); process.exit(1); });
