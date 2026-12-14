#!/bin/sh
# Installs crossmem and connects Codex to Claude Code's memory.
#
#   curl -fsSL https://raw.githubusercontent.com/yagcioglutoprak/crossmem/main/install.sh | sh
#
# CROSSMEM_INSTALL_DIR  where the binary goes (default: ~/.local/bin)
# CROSSMEM_VERSION      a release tag such as v0.1.0 (default: the latest release)
# CROSSMEM_NO_INIT=1    install the binary only, do not touch the Codex config
set -eu

repo="yagcioglutoprak/crossmem"
dir="${CROSSMEM_INSTALL_DIR:-$HOME/.local/bin}"
version="${CROSSMEM_VERSION:-latest}"

fail() {
	echo "crossmem install: $1" >&2
	exit 1
}

case "$(uname -s)" in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	*) fail "this script supports macOS and Linux. On other systems use: go install github.com/$repo@latest" ;;
esac
case "$(uname -m)" in
	arm64 | aarch64) arch=arm64 ;;
	x86_64 | amd64) arch=amd64 ;;
	*) fail "unsupported CPU: $(uname -m)" ;;
esac

if [ "$version" = latest ]; then
	base="https://github.com/$repo/releases/latest/download"
else
	base="https://github.com/$repo/releases/download/$version"
fi
# For testing the script against a local folder of release files.
base="${CROSSMEM_DOWNLOAD_BASE:-$base}"

command -v curl >/dev/null 2>&1 || fail "curl is needed"
archive="crossmem_${os}_${arch}.tar.gz"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

echo "Downloading $archive"
curl -fsSL "$base/$archive" -o "$tmp/$archive" || fail "could not download $base/$archive"
curl -fsSL "$base/checksums.txt" -o "$tmp/checksums.txt" || fail "could not download the checksums"

want="$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")"
[ -n "$want" ] || fail "no checksum for $archive in checksums.txt"
if command -v sha256sum >/dev/null 2>&1; then
	got="$(sha256sum "$tmp/$archive" | awk '{ print $1 }')"
else
	got="$(shasum -a 256 "$tmp/$archive" | awk '{ print $1 }')"
fi
[ "$got" = "$want" ] || fail "checksum mismatch for $archive: the download is damaged or was changed"

tar -xzf "$tmp/$archive" -C "$tmp" crossmem
mkdir -p "$dir"
mv "$tmp/crossmem" "$dir/crossmem"
chmod 755 "$dir/crossmem"
echo "Installed $("$dir/crossmem" version) in $dir"

case ":$PATH:" in
	*":$dir:"*) ;;
	*) echo "Note: $dir is not on your PATH. Add it to use the crossmem command directly." ;;
esac

if [ "${CROSSMEM_NO_INIT:-}" = 1 ]; then
	exit 0
fi
echo
"$dir/crossmem" init
