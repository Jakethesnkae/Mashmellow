#!/bin/sh
# Rehearses a release with throwaway keys and a stand-in for GitHub.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
mkdir -p "$t/bin" "$t/keys" "$t/repo/apps/desktop" "$t/published"
cp "$here/release.sh" "$t/repo/apps/"
cp "$here/desktop/package.json" "$t/repo/apps/desktop/"
tag="v$(sed -n 's/^  "version": "\(.*\)",$/\1/p' "$here/desktop/package.json")"
cat > "$t/bin/gh" <<GH
#!/bin/sh
case "\$1 \$2" in
"run list") echo 1 ;;
"run watch") ;;
"run download") mkdir -p "\$7" && echo app > "\$7/Mashmellow-\$5.exe" ;;
"release create") shift 3; for f; do case "\$f" in --*) break ;; esac; cp "\$f" "$t/published/"; done ;;
esac
GH
chmod +x "$t/bin/gh"
ssh-keygen -q -t ed25519 -N "" -f "$t/keys/release"
printf 'mashmellow namespaces="mashmellow-release" %s\n' "$(cut -d' ' -f1,2 "$t/keys/release.pub")" > "$t/repo/apps/release-signers"
export MASHMELLOW_KEYS="$t/keys" PATH="$t/bin:$PATH"
cd "$t/repo"
git init -q && git add -A && git -c user.name=t -c user.email=t@example.com commit -qm test
must_fail() { if "$@" >/dev/null 2>&1; then echo "this must not work: $*" >&2; exit 1; fi; }
release() { echo "$1" | sh apps/release.sh "$2" win; }
must_fail release no "$tag"
must_fail release v9.9.9 v9.9.9
[ -z "$(ls "$t/published")" ]
release "$tag" "$tag"
cd "$t/published"
check() { ssh-keygen -Y verify -f "$t/repo/apps/release-signers" -I mashmellow -n mashmellow-release -s SHA256SUMS.sig < SHA256SUMS >/dev/null 2>&1 && { sha256sum -c SHA256SUMS || shasum -a 256 -c SHA256SUMS; } >/dev/null 2>&1; }
check
grep -q "^$tag " VERSION
echo evil >> Mashmellow-win.exe
must_fail check
{ sha256sum Mashmellow-win.exe VERSION || shasum -a 256 Mashmellow-win.exe VERSION; } > SHA256SUMS 2>/dev/null
must_fail check
echo "a release passes, and a changed one does not, even with new checksums"
