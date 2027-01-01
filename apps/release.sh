#!/bin/sh
# Makes a release, on your own computer: apps/release.sh v0.1.0 win
# Name what to include: win, mac, linux, android, ios. It takes what GitHub built
# for exactly the commit you have here, signs it with keys that GitHub never
# sees, and publishes it.
# Needs git, gh and ssh-keygen. For android also Java and apksigner.
set -eu
cd "$(dirname "$0")/.."
tag="${1:-}"
[ $# -eq 0 ] || shift
keys="${MASHMELLOW_KEYS:-$HOME/.mashmellow-release}"
stop() { echo "$1" >&2; exit 1; }
version=$(sed -n 's/^  "version": "\(.*\)",$/\1/p' apps/desktop/package.json)
[ "$tag" = "v$version" ] && [ $# -gt 0 ] || stop "Say the version in apps/desktop/package.json and what to include: apps/release.sh v$version win"
[ -f "$keys/release" ] && [ -f apps/release-signers ] || stop "Run apps/release-keys.sh first."
[ -z "$(git status --porcelain)" ] || stop "Commit your changes first."
sums() { if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

commit=$(git rev-parse HEAD)
run=$(gh run list --workflow build.yml --commit "$commit" --json databaseId -q '.[0].databaseId')
[ -n "$run" ] || stop "GitHub has not built $commit. Push it first."
gh run watch "$run" --exit-status >/dev/null || stop "That build failed or was cancelled. Try it again with: gh run rerun $run --failed"
git log -1 --format='%h %an, %ad%n    %s'
printf 'Sign and publish this commit as %s, with %s? Type the version again: ' "$tag" "$*"
read -r answer
[ "$answer" = "$tag" ] || stop "Nothing was published."

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/out"
for part; do
	gh run download "$run" -n "$part" -D "$work/$part"
	if [ "$part" = android ]; then
		# replaces the throwaway signature that the build was tested with
		mv "$work/android/Mashmellow-android.apk" "$work/unsigned.apk"
		apksigner sign --ks "$keys/android.jks" --ks-key-alias mashmellow --min-sdk-version 26 --v4-signing-enabled false --out "$work/android/Mashmellow-android.apk" "$work/unsigned.apk"
	fi
	mv "$work/$part"/* "$work/out/"
done
# signed too, so that an old release cannot be passed off as a new one
printf '%s %s\n' "$tag" "$commit" > "$work/out/VERSION"
(cd "$work/out" && sums -- * > "$work/SHA256SUMS")
mv "$work/SHA256SUMS" "$work/out/"
ssh-keygen -Y sign -f "$keys/release" -n mashmellow-release "$work/out/SHA256SUMS"
ssh-keygen -Y verify -f apps/release-signers -I mashmellow -n mashmellow-release -s "$work/out/SHA256SUMS.sig" < "$work/out/SHA256SUMS"
gh release create "$tag" "$work"/out/* --target "$commit" --title "Mashmellow $tag" --generate-notes --notes "On Windows, take the file that ends in x64.exe, or arm64.exe for a PC with an ARM processor. Windows warns about an unknown publisher: choose More info, then Run anyway. The README says how to check the signature."
