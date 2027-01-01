#!/bin/sh
# Run once, on your own computer, never in a build: makes the two keys that
# releases are signed with. They must not be put on GitHub, so that someone who
# gets into the account still cannot sign anything. Choose strong passphrases.
set -eu
cd "$(dirname "$0")/.."
keys="${MASHMELLOW_KEYS:-$HOME/.mashmellow-release}"
[ ! -e "$keys" ] || { echo "$keys exists already. New keys would lock out everyone who trusts the old ones." >&2; exit 1; }
umask 077
mkdir -p "$keys"
echo "1 of 2: the key for the list of files in each release"
ssh-keygen -t ed25519 -C mashmellow-release -f "$keys/release"
echo "2 of 2: the key for the Android app"
keytool -genkeypair -keystore "$keys/android.jks" -storetype PKCS12 -alias mashmellow -keyalg RSA -keysize 4096 -validity 10000 -dname "CN=Mashmellow"
printf 'mashmellow namespaces="mashmellow-release" %s\n' "$(cut -d' ' -f1,2 "$keys/release.pub")" > apps/release-signers
chmod 644 apps/release-signers
echo
echo "Done. Commit apps/release-signers, it is public. Copy the folder $keys to an offline disk and keep it private:"
echo "without it nobody can update the Android app or sign a release again."
