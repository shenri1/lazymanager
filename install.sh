#!/bin/sh
# Installs lazymanager from a GitHub release.
# Environment: VERSION (default: latest), BIN_DIR (default: ~/.local/bin).
set -eu

repo=shenri1/lazymanager

die() {
	echo "install.sh: $*" >&2
	exit 1
}

fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -qO "$2" "$1"
	else
		die "curl or wget is required"
	fi || die "download failed: $1"
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d ' ' -f 1
	elif command -v sha256 >/dev/null 2>&1; then
		sha256 -q "$1"
	else
		die "sha256sum, shasum or sha256 is required"
	fi
}

# Everything runs from main, so a truncated "curl | sh" does nothing.
main() {
	case $(uname -s) in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	FreeBSD) os=freebsd ;;
	*) die "no binary for system $(uname -s)" ;;
	esac
	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "no binary for architecture $(uname -m)" ;;
	esac

	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT

	version=${VERSION:-}
	if [ -z "$version" ]; then
		fetch "https://api.github.com/repos/$repo/releases/latest" "$tmp/latest.json"
		version=$(sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' "$tmp/latest.json")
		[ -n "$version" ] || die "could not find the latest release"
	fi
	version=${version#v}

	file=lazymanager_${version}_${os}_${arch}.tar.gz
	url=https://github.com/$repo/releases/download/v$version
	fetch "$url/$file" "$tmp/$file"
	fetch "$url/checksums.txt" "$tmp/checksums.txt"

	want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/checksums.txt")
	[ -n "$want" ] || die "$file is not listed in checksums.txt"
	got=$(sha256_of "$tmp/$file")
	[ "$got" = "$want" ] || die "checksum mismatch for $file"

	tar -xzf "$tmp/$file" -C "$tmp" lazymanager
	bin_dir=${BIN_DIR:-$HOME/.local/bin}
	mkdir -p "$bin_dir"
	# Remove first: overwriting a running binary fails with "Text file busy".
	rm -f "$bin_dir/lazymanager"
	cp "$tmp/lazymanager" "$bin_dir/lazymanager"
	chmod 755 "$bin_dir/lazymanager"
	echo "lazymanager $version installed to $bin_dir/lazymanager"

	case ":$PATH:" in
	*":$bin_dir:"*) ;;
	*) echo "warning: $bin_dir is not in your PATH" >&2 ;;
	esac
}

main
