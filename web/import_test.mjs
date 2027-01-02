// The formats, as the source of each tool writes them: node --test web/import_test.mjs
import test from 'node:test';
import { deepEqual, equal, match } from 'node:assert/strict';
import { readImport } from './static/js/import.js';

const key = '-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----\n';
const read = (files) => readImport(Object.entries(files).map(([name, text]) => ({ name, text })));

test('the CSV template of Termius, as Excel may save it', () => {
  const r = read({ 'hosts.csv': '\uFEFFGroups,Label,Tags,Hostname/IP,Protocol,Port,Username,Password\r\nWork/Web,"web, main","a,b",10.0.0.1,ssh,2222,root,"p""w, \r\nx"\r\n,sw,,10.0.0.2,Telnet,,,\r\n,desk,,10.0.0.3,rdp,,,\r\n,none,,,ssh,,,\r\n\r\n' });
  deepEqual(r.hosts.map((h) => [h.group, h.name, h.tags, h.addr, h.proto, h.port, h.user, h.password]), [['Work/Web', 'web, main', 'a,b', '10.0.0.1', '', '2222', 'root', 'p"w, \r\nx'], ['', 'sw', '', '10.0.0.2', 'telnet', '', '', '']]);
  equal(r.problems.length, 2);
  equal(read({ 'h.csv': 'Label;Hostname/IP\nx;1.2.3.4' }).hosts[0].addr, '1.2.3.4');
});

test('the whole folder of termius-export gives each host once', () => {
  const host = (label, port, more) => ({ alias: label, label, address: 'srv', port, username: 'u', password: '', group: 'A/B', tags: ['x', 'y'], identity_file: '', key: null, agent_forward: false, forwards: [], ...more });
  const r = read({
    'export.json': JSON.stringify({ model_version: 2, hosts: [
      host('My web', 22, { identity_file: 'C:\\out\\keys\\My_key', key: { label: 'My key' }, agent_forward: true, forwards: [{ label: '', type: 'Local', local_port: 5433, target_host: '::1', target_port: 5432 }, { label: 'px', type: 'Dynamic', local_port: 1080 }] }),
      host('db', 22, { password: 'pw' }), host('other', 23, { proxy: { kind: 'socks5', host: 'px' } })], keys: [{ label: 'My key', file: 'C:\\out\\keys\\My_key', passphrase: 'open' }] }),
    'hosts.csv': 'Groups,Label,Tags,Hostname,Protocol,Port,Username,Password,IdentityFile,KeyLabel,KeyPassphrase,ProxyType,ProxyHost,ProxyPort\nA/B,My web,"x,y",srv,ssh,22,u,,/out/keys/My_key,My key,open,,,\n',
    sshconfig: '# Generated\n\nHost My-web\n    HostName srv\n    User u\n    IdentityFile "/out/keys/My_key"\n', 'termix-hosts.json': '{"hosts":[]}', known_hosts: 'srv ssh-ed25519 AAAA',
    My_key: key, 'My_key.pub': 'ssh-ed25519 AAAA', 'README.txt': 'These private keys, and so on.\n',
  });
  deepEqual(r.hosts.map((h) => h.name), ['My web', 'db', 'other']); // two with the same address stay two
  deepEqual(r.keys.map((k) => [k.name, k.passphrase]), [['My key', 'open']]);
  const [web, db] = r.hosts;
  equal(web.key, r.keys[0]);
  equal(db.key, undefined); // and do not get each other's key
  deepEqual([web.agent, web.group, web.tags, db.password], ['1', 'A/B', 'x,y', 'pw']);
  deepEqual(web.rules, [{ name: 'Local 5433', type: 'local', bind: '5433', target: '[::1]:5432' }, { name: 'px', type: 'dynamic', bind: '1080', target: '' }]);
  equal(r.problems.length, 1); // the proxy
});

test('termius-exporter with keys, passphrases and snippets', () => {
  const r = read({ 'termius_hosts.csv': '\uFEFFLabel,Host,Port,Username,Password,SSH_Key,OS\nweb,10.0.0.1,22,root,,prod: main,ubuntu\nlost,10.0.0.2,22,root,,gone,\nold,10.0.0.3,22,root,,putty,\n', 'prod_ main.pem': key, 'prod_ main.passphrase': ' secret ', 'putty.pem': 'PuTTY-User-Key-File-3: ssh-ed25519\n', 'snippets.csv': '\uFEFFLabel,Script\n"Disk","df -h\\necho ""done"""\n' });
  equal(r.hosts[0].key.passphrase, ' secret ');
  deepEqual(r.snippets, [{ name: 'Disk', code: 'df -h\necho "done"' }]);
  equal(r.problems.length, 3);
  match(r.problems[0], /PuTTYgen/);
});

test('share links and an SSH config', () => {
  deepEqual(read({ '': 'https://account.termius.com/host-sharing#ip=192.168.1.102&port=3306&label=My%20db&username=admin&os=debian\nhttps://account.termius.com/host-sharing#ip=10.0.0.9\n' }).hosts.map((h) => [h.name, h.addr, h.port, h.user]), [['My db', '192.168.1.102', '3306', 'admin'], ['10.0.0.9', '10.0.0.9', '', '']]);
  const r = read({ '': 'Host a b\n  HostName=1.1.1.1\n  Port 2200\nHost *\n  User x\n# Host c\nHost d\n  ProxyJump a\n' });
  deepEqual(r.hosts.map((h) => [h.name, h.addr, h.port, h.user, h.jump]), [['a', '1.1.1.1', '2200', '', undefined], ['b', '1.1.1.1', '2200', '', undefined], ['d', 'd', '', '', 'a']]);
});

test('things that are not an import', () => deepEqual(read({ 'x.json': '{broken', 'y.txt': 'hello, world', 'z.csv': 'a,b\n1,2' }), { hosts: [], keys: [], snippets: [], problems: [] }));
