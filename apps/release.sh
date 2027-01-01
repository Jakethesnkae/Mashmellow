#!/bin/sh
# Makes a release, on your own computer: apps/release.sh v0.1.0
# It takes what GitHub built for exactly the commit you have here, signs it with
# keys that GitHub never sees, and publishes it.
# Needs gh, Java, apksigner (Android build tools) and ssh-keygen.
set -eu
cd "$(dirname "$0")/.."
tag="${1:-}"
keys="${MASHMELLOW_KEYS:-$HOME/.mashmellow-release}"
stop() { echo "$1" >&2; exit 1; }
echo "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || stop "Say which version, such as v0.1.0."
[ -f "$keys/release" ] && [ -f "$keys/android.jks" ] || stop "Run apps/release-keys.sh first."
[ -z "$(git status --porcelain)" ] || stop "Commit your changes first."
sums() { if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

commit=$(git rev-parse HEAD)
run=$(gh run list --workflow build.yml --commit "$commit" --status success --json databaseId -q '.[0].databaseId')
[ -n "$run" ] || stop "GitHub has no successful build of $commit."
git log -1 --format='%h %an, %ad%n    %s'
printf 'Sign and publish this commit as %s? Type the version again: ' "$tag"
read -r answer
[ "$answer" = "$tag" ] || stop "Nothing was published."

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/out"
gh run download "$run" -D "$work/in"
mv "$work"/in/*/* "$work/out/"
# replaces the throwaway signature that the build was tested with
mv "$work/out/Mashmellow-android.apk" "$work/unsigned.apk"
apksigner sign --ks "$keys/android.jks" --ks-key-alias mashmellow --min-sdk-version 26 --v4-signing-enabled false --out "$work/out/Mashmellow-android.apk" "$work/unsigned.apk"
# signed too, so that an old release cannot be passed off as a new one
printf '%s %s\n' "$tag" "$commit" > "$work/out/VERSION"
(cd "$work/out" && sums -- * > "$work/SHA256SUMS")
mv "$work/SHA256SUMS" "$work/out/"
ssh-keygen -Y sign -f "$keys/release" -n mashmellow-release "$work/out/SHA256SUMS"
ssh-keygen -Y verify -f apps/release-signers -I mashmellow -n mashmellow-release -s "$work/out/SHA256SUMS.sig" < "$work/out/SHA256SUMS"
gh release create "$tag" "$work"/out/* --target "$commit" --title "Mashmellow $tag" --generate-notes
