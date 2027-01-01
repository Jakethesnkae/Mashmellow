#!/bin/sh
# Run once, on your own computer, never in a build: makes the key that releases
# are signed with. Before the first Android release, run it again with the word
# android for the key of that app. The keys must not be put on GitHub, so that
# someone who gets into the account still cannot sign anything.
set -eu
cd "$(dirname "$0")/.."
keys="${MASHMELLOW_KEYS:-$HOME/.mashmellow-release}"
file="$keys/release"
[ "${1:-}" != android ] || file="$keys/android.jks"
[ ! -e "$file" ] || { echo "$file exists already. A new key would lock out everyone who trusts the old one." >&2; exit 1; }
umask 077
mkdir -p "$keys"
echo "Choose a strong passphrase. You need it for every release."
if [ "${1:-}" = android ]; then
	keytool -genkeypair -keystore "$file" -storetype PKCS12 -alias mashmellow -keyalg RSA -keysize 4096 -validity 10000 -dname "CN=Mashmellow"
else
	ssh-keygen -t ed25519 -C mashmellow-release -f "$file"
	printf 'mashmellow namespaces="mashmellow-release" %s\n' "$(cut -d' ' -f1,2 "$file.pub")" > apps/release-signers
	chmod 644 apps/release-signers
	echo "Now publish the public half:"
	echo '  git add apps/release-signers && git commit -m "Add the release key" && git push'
fi
echo "Copy the folder $keys to an offline disk and keep it private. It cannot be replaced."
