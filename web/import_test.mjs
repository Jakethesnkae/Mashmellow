// The formats, as the source of each tool writes them: node --test web/import_test.mjs
import test from 'node:test';
import { deepEqual, equal, match } from 'node:assert/strict';
import { decode, readImport } from './static/js/import.js';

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
      host('db', 22, { password: 'pw' }), host('other', 23, { proxy: { kind: 'socks5', host: 'px', port: 1080, username: 'a', password: 'b@' } })], keys: [{ label: 'My key', file: 'C:\\out\\keys\\My_key', passphrase: 'open' }] }),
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
  equal(r.hosts[2].proxy, 'socks5://a:b%40@px:1080');
  deepEqual(r.problems, []);
});

test('termius-exporter with keys, passphrases and snippets', () => {
  const r = read({ 'termius_hosts.csv': '\uFEFFLabel,Host,Port,Username,Password,SSH_Key,OS\nweb,10.0.0.1,22,root,,prod: main,ubuntu\nlost,10.0.0.2,22,root,,gone,\nold,10.0.0.3,22,root,,putty,\n', 'prod_ main.pem': key, 'prod_ main.passphrase': ' secret ', 'putty.pem': 'PuTTY-User-Key-File-3: ssh-ed25519\n', 'snippets.csv': '\uFEFFLabel,Script\n"Disk","df -h\\necho ""done"""\n' });
  equal(r.hosts[0].key.passphrase, ' secret ');
  deepEqual(r.snippets, [{ name: 'Disk', code: 'df -h\necho "done"' }]);
  equal(r.problems.length, 2); // the PuTTY key is told once
  match(r.problems[0], /PuTTYgen/);
  match(r.problems[1], /gone.*lost/);
});

test('share links and an SSH config', () => {
  deepEqual(read({ '': 'https://account.termius.com/host-sharing#ip=192.168.1.102&port=3306&label=My%20db&username=admin&os=debian\nhttps://account.termius.com/host-sharing#ip=10.0.0.9\n' }).hosts.map((h) => [h.name, h.addr, h.port, h.user]), [['My db', '192.168.1.102', '3306', 'admin'], ['10.0.0.9', '10.0.0.9', '', '']]);
  const r = read({ '': 'Host a b\n  HostName=1.1.1.1\n  Port 2200\nHost *\n  User x\n# Host c\nHost d\n  ProxyJump a\n' });
  deepEqual(r.hosts.map((h) => [h.name, h.addr, h.port, h.user, h.jump]), [['a', '1.1.1.1', '2200', '', undefined], ['b', '1.1.1.1', '2200', '', undefined], ['d', 'd', '', '', 'a']]);
});

test('PuTTY and KiTTY, as regedit saves them', () => {
  const reg = 'Windows Registry Editor Version 5.00\r\n\r\n[HKEY_CURRENT_USER\\Software\\SimonTatham\\PuTTY\\Sessions]\r\n\r\n[HKEY_CURRENT_USER\\Software\\SimonTatham\\PuTTY\\Sessions\\Default%20Settings]\r\n"HostName"=""\r\n\r\n'
    + '[HKEY_CURRENT_USER\\Software\\SimonTatham\\PuTTY\\Sessions\\My%20box]\r\n"HostName"="root@10.0.0.1"\r\n"PortNumber"=dword:000008ae\r\n"Protocol"="ssh"\r\n"UserName"=""\r\n"PublicKeyFile"="C:\\\\Users\\\\é\\\\work.ppk"\r\n"ProxyMethod"=dword:00000000\r\n"ProxyHost"="proxy"\r\n"AgentFwd"=dword:00000001\r\n"PortForwardings"="L8080=localhost:80,D1080=,4R127.0.0.1:9000=db:90"\r\n\r\n'
    + '[HKEY_CURRENT_USER\\Software\\9bis.com\\KiTTY\\Sessions\\com1]\r\n"HostName"="x"\r\n"Protocol"="serial"\r\n';
  const r = read({ 'putty.reg': decode(new Uint8Array([0xff, 0xfe, ...Buffer.from(reg, 'utf16le')])), 'work.pem': key });
  equal(r.hosts.length, 1);
  const [h] = r.hosts;
  deepEqual([h.name, h.addr, h.port, h.user, h.agent, h.key], ['My box', '10.0.0.1', '2222', 'root', '1', r.keys[0]]);
  deepEqual(h.rules.map((x) => [x.type, x.bind, x.target]), [['local', '8080', 'localhost:80'], ['dynamic', '1080', ''], ['remote', '9000', 'db:90']]);
  deepEqual(r.problems, ['Left out, because Mashmellow does not have serial: com1']);
});

test('MobaXterm', () => {
  const line = (host, port, user, gate, file) => `#109#0%${host}%${port}%${user}%%-1%-1%%${gate}%22%%0%0%0%${file}%%-1%0%0%0%%1080%%0%0%1%%0%%%%0%-1%-1%0#MobaFont%10%0#0# #-1`;
  const r = read({ 'a.mxtsessions': decode(Buffer.from(`[Bookmarks]\r\nSubRep=\r\nImgNum=42\r\ngate= ${line('10.0.0.1', 22, '<default>', '', '')}\r\n[Bookmarks_1]\r\nSubRep=Work\\DB\r\nImgNum=41\r\ncafé=${line('10.0.0.2', 2200, 'root', '10.0.0.1', '_CurrentDrive_:\\k\\id.ppk')}\r\nold=#98#1%10.0.0.3%23%%%2%%22\r\nwin=#91#4%10.0.0.4%3389%x\r\n`, 'latin1')) });
  deepEqual(r.hosts.map((h) => [h.group, h.name, h.addr, h.port, h.user, h.proto, h.jump || '']), [['', 'gate', '10.0.0.1', '22', '', '', ''], ['Work/DB', 'café', '10.0.0.2', '2200', 'root', '', '10.0.0.1'], ['Work/DB', 'old', '10.0.0.3', '23', '', 'telnet', '']]);
  deepEqual(r.problems, ['Left out, because Mashmellow does not have RDP: win', 'The key id.ppk is not among the files. It is for: café']);
});

test('mRemoteNG', () => {
  const r = read({ 'confCons.xml': '<?xml version="1.0" encoding="utf-8"?>\n<mrng:Connections xmlns:mrng="http://mremoteng.org" Name="Connections" FullFileEncryption="false" ConfVersion="2.6">\n<Node Name="A &amp; B" Type="Container" Username="boss" Port="22" Protocol="SSH2"><Node Name="in" Type="Container" Username="" InheritUsername="true"><Node Name="web" Type="Connection" Username="" Password="enc" Hostname="10.0.0.1" Protocol="SSH2" SSHTunnelConnectionName="gate" Port="2222" InheritUsername="true" InheritPort="false" /></Node></Node>\n<Node Name="gate" Type="Connection" Username="u" Password="" Hostname="10.0.0.2" Protocol="SSH1" Port="22"><PluginData /></Node><Node Name="pc" Type="Connection" Hostname="10.0.0.3" Protocol="RDP" Port="3389" />\n</mrng:Connections>' });
  deepEqual(r.hosts.map((h) => [h.group, h.name, h.addr, h.port, h.user, h.jump ?? '']), [['A & B/in', 'web', '10.0.0.1', '2222', 'boss', 'gate'], ['', 'gate', '10.0.0.2', '22', 'u', '']]);
  equal(r.problems.length, 2);
  match(read({ 'c.xml': '<mrng:Connections xmlns:mrng="x" FullFileEncryption="true">abc</mrng:Connections>' }).problems[0], /encrypted/);
  deepEqual(read({ 'c.csv': 'Name;Id;Parent;NodeType;Username;Password;Hostname;Port;Protocol\nF;1;0;Container;;;;22;SSH2\nweb;2;1;Connection;u;p;10.0.0.1;22;SSH2\n' }).hosts.map((h) => [h.name, h.password, h.proto]), [['web', 'p', '']]);
});

test('things that are not an import', () => deepEqual(read({ 'x.json': '{broken', 'y.txt': 'hello, world', 'z.csv': 'a,b\n1,2' }), { hosts: [], keys: [], snippets: [], problems: [] }));
