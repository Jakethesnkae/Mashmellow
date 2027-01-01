#!/bin/sh
# Run once, on your own computer: makes the key that signs the Android app and
# gives it to GitHub's builds. Needs Java (keytool) and the GitHub CLI (gh).
set -eu
file="${1:-mashmellow-android.jks}"
[ ! -e "$file" ] || { echo "$file exists already, and a new key would stop updates. Nothing was changed." >&2; exit 1; }
pass=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')
umask 077
KEYPASS="$pass" keytool -genkeypair -keystore "$file" -storetype PKCS12 -alias mashmellow -keyalg RSA -keysize 4096 -validity 10000 -dname "CN=Mashmellow" -storepass:env KEYPASS
[ "${2:-}" = local ] || {
	base64 < "$file" | tr -d '\n' | gh secret set ANDROID_KEYSTORE
	printf %s "$pass" | gh secret set ANDROID_KEYSTORE_PASSWORD
}
printf '%s\n' "$pass" > "$file.password"
echo "Keep $file and $file.password somewhere safe and private. Without them you can never update the app."
