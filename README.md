# Mashmellow

An open source SSH client. Install the app and use it: no account, no cloud.
If you want the same hosts on several devices, you can run your own sync server,
which cannot read what it stores.

| Part | What it does |
| --- | --- |
| **Apps** for Windows, Mac, Linux, Android and iPhone | SSH and Telnet terminals, SFTP, port forwarding, snippets, keys. Nothing else is needed. |
| **Sync server**, in Docker (optional) | Accounts, devices and encrypted vaults. It never connects to your hosts. |
| **Browser console**, on the sync server (optional) | See which devices are up to date, edit what is synced, share vaults, invite people, sign out devices. No SSH. |

## Run a sync server (optional)

```sh
git clone https://github.com/Jakethesnkae/Mashmellow
cd Mashmellow
docker compose up -d --build
docker compose logs    # shows your setup code
```

Open `http://your-server:8080`, or **Sync** in an app, choose **New account** and
enter the setup code. This first account is the admin and can invite others.

Put the server behind a reverse proxy with https (Caddy, Traefik, nginx) before
you use it outside your home network. The apps and the browser console refuse
plain http for public addresses.

| Setting | Default | |
| --- | --- | --- |
| `MASHMELLOW_SETUP_CODE` | random, in the log | code for the first account |
| `MASHMELLOW_ADDR` | `:8080` | address to listen on |
| `MASHMELLOW_DATA` | `/data` in Docker | folder with the data file |

Back up the `/data` volume, or use **Sync → Server backup**.

## Get the apps

Download them from **Releases** once there is one. Every push also makes test
builds: open the latest run under **Actions** and look under **Artifacts**. Test
builds are not signed, and Android will not install one over another.

Windows and Mac warn about an unknown developer, because that needs a paid
certificate. On an iPhone the file has to be signed with your own Apple account,
for example with AltStore.

### Move from another app

**Hosts → Import** works in every app and in the browser console. It reads:

| From | What to choose |
| --- | --- |
| PuTTY, KiTTY | the `.reg` file that `reg export HKCU\Software\SimonTatham\PuTTY\Sessions putty.reg` makes (KiTTY: `HKCU\Software\9bis.com\KiTTY\Sessions`) |
| MobaXterm | the `.mxtsessions` file you get by exporting your sessions |
| mRemoteNG | `confCons.xml`, or a CSV export, which has the passwords too |
| OpenSSH | `~/.ssh/config`, with jump hosts |
| Anything else | a CSV file with a column for the address |

Choose your private keys along with these files, and hosts get the right one.
Keys that end in `.ppk` must first be saved as OpenSSH keys in PuTTYgen.

Termius has no export of its own. What can be read:

- the folder made by [termius-export](https://github.com/y01and3/termius-export),
  which reads the data of your own Termius app. It brings hosts, groups, tags,
  passwords, keys with their passphrase, and port forwarding. It is not part of
  this project, so look at it before you run it.
- a CSV file with the columns of the Termius template
- links from **Share** in Termius, without passwords or keys

Delete the exported files afterwards: passwords and keys in them are not
encrypted. termius-export leaves out jump hosts, so set those again by hand.
Mashmellow cannot connect through a proxy; the import lists hosts that need one.

### Check a download

Releases are signed with a key that is not on GitHub, so a broken-into account
cannot make a release that passes this check. Get `apps/release-signers` once
and keep your copy, because the one on GitHub could be swapped. Then, in the
folder with the download, `SHA256SUMS` and `SHA256SUMS.sig`:

```sh
ssh-keygen -Y verify -f release-signers -I mashmellow -n mashmellow-release \
  -s SHA256SUMS.sig < SHA256SUMS && sha256sum -c --ignore-missing SHA256SUMS
```

Mashmellow does not update itself. If that is ever added, it must do this same
check with a key built into the app, refuse older versions (the signed `VERSION`
file says which one it is), and never trust a checksum on its own.

### Make a release

On your own computer, with [Git](https://git-scm.com) and the
[GitHub CLI](https://cli.github.com), signed in with `gh auth login`. On Windows,
type these in Git Bash.

Once, to make the key and publish its public half:

```sh
sh apps/release-keys.sh
git add apps/release-signers && git commit -m "Add the release key" && git push
```

For each release, name the version in `apps/desktop/package.json` and what to
include (`win`, `mac`, `linux`, `android`, `ios`). It waits for GitHub's build:

```sh
sh apps/release.sh v0.1.0 win
```

Android needs Java, `apksigner` and a key of its own: `sh apps/release-keys.sh android`.

## Security

- Without sync there is no password. Your vaults are encrypted with a random key
  in `device.key`, in the same folder. Like the keys in `~/.ssh`, that protects
  them from other users of the device but not from programs you run. Encrypt
  your disk, and back up both files together.
- Only this device's own window can use the app's engine. The address that
  `bin/mashmellow` prints contains the key to it, so do not share it.
- With sync, your password is stretched with Argon2id on your device. One half unlocks your
  account key and never leaves the device. The other half signs you in.
- Each vault has its own key, sealed to every member (X25519). Contents are
  encrypted with AES-256-GCM. Nobody can reset a lost password.
- The server can see names of people, who shares with whom, and when and how
  much is synced. It hands out people's public keys, so a hacked server could
  trick someone into sharing a *new* vault with it. Share through servers you trust.
- Everyone in a shared vault can read its passwords and keys, whatever their
  role, because their device needs them. After removing someone, change them.
- The browser console is only as trustworthy as the server that sends it. The
  apps do not have that weakness.

## Folders

```
cmd/mashmellow          the app's engine
cmd/mashmellow-server   the sync server
cmd/console             the browser console (WebAssembly)
internal/crypt          all encryption
internal/store          what a device keeps, and how edits are merged
internal/syncer         device side of syncing
internal/cloud          server side of syncing
internal/remote         SSH, terminals, SFTP, forwarding, keys
internal/api            what the interface talks to
internal/e2e            tests with real servers, devices and connections
web/static              the interface, shared by everything
mobile                  entry point for the phone apps
apps/                   desktop, Android and iPhone shells
```

## Work on it

Needs Go 1.26 or newer. `make` builds the server and the engine into `bin/`,
`make test` runs the tests. Running `bin/mashmellow` prints an address to open.
For the desktop window: `make app && cd apps/desktop && npm ci && npm start`.
For the phones: `apps/build-mobile.sh android` or `ios`, then open `apps/android`
in Android Studio, or run `xcodegen` in `apps/ios`.
