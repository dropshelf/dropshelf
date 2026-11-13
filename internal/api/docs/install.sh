#!/bin/sh
# Installs the dropshelf CLI for {{.BaseURL}}, which runs {{.Version}}, and signs in to it.
#
#   curl -fsSL {{.BaseURL}}/install.sh | sh
#
# The CLI comes from the project's releases ({{.Downloads}}), or from the mirror in
# DROPSHELF_DOWNLOAD_URL, and is checked against the release's SHA256SUMS before it is installed. It
# goes into DROPSHELF_INSTALL_DIR, or ~/.local/bin, replacing a dropshelf already there; nothing else
# on the machine is changed. It then moves to the newest patch of the instance's release line and
# signs in. DROPSHELF_NO_LOGIN=1 installs without signing in; DROPSHELF_LOGIN=1 signs in even when
# no terminal can be found, reading from this script's input.
#
# Everything is inside main, called on the last line, so a download cut short runs nothing.

main() {
	set -eu
	instance={{sh .BaseURL}}
	version={{sh .Version}}
	base="${DROPSHELF_DOWNLOAD_URL:-}"
	[ -n "$base" ] || base={{sh .Downloads}}
	base="${base%/}"
	dir="${DROPSHELF_INSTALL_DIR:-$HOME/.local/bin}"
	dir="${dir%/}"

	case "$(uname -s)" in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	MINGW* | MSYS* | CYGWIN*) fail "on Windows, run this in PowerShell instead: irm $instance/install.ps1 | iex" ;;
	*) fail "there is no dropshelf build for $(uname -s)" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) fail "there is no dropshelf build for $(uname -m)" ;;
	esac

	command -v curl >/dev/null 2>&1 || fail "curl is needed to download dropshelf"
	if command -v sha256sum >/dev/null 2>&1; then
		sum="sha256sum"
	elif command -v shasum >/dev/null 2>&1; then
		sum="shasum -a 256"
	else
		fail "sha256sum or shasum is needed to check the download"
	fi

	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT
{{- if .Released}}
	where="$base/download/$version"
	archive="dropshelf_${version}_${os}_${arch}.tar.gz"
	curl -fsSL "$where/SHA256SUMS" -o "$tmp/SHA256SUMS" || fail "could not download $where/SHA256SUMS"
{{- else}}
	# This instance runs a development build, which no release made: install the newest release.
	where="$base/latest/download"
	curl -fsSL "$where/SHA256SUMS" -o "$tmp/SHA256SUMS" || fail "could not download $where/SHA256SUMS"
	archive="$(sed -n "s/^[0-9a-f]*  \(dropshelf_.*_${os}_${arch}\.tar\.gz\)$/\1/p" "$tmp/SHA256SUMS" | head -n 1)"
	[ -n "$archive" ] || fail "the newest release has no build for ${os}_${arch}"
{{- end}}

	echo "Downloading $archive"
	curl -fsSL "$where/$archive" -o "$tmp/$archive" || fail "could not download $where/$archive"
	awk -v a="$archive" '$2 == a' "$tmp/SHA256SUMS" >"$tmp/expected"
	[ -s "$tmp/expected" ] || fail "SHA256SUMS does not list $archive"
	(cd "$tmp" && $sum -c expected >/dev/null 2>&1) || fail "$archive does not match its checksum in SHA256SUMS; nothing was installed"
	tar -xzf "$tmp/$archive" -C "$tmp"

	bin="$dir/dropshelf"
	mkdir -p "$dir"
	if [ -e "$bin" ]; then
		echo "Replacing $("$bin" --version 2>/dev/null | head -n 1 || echo "the dropshelf in $dir")"
	fi
	# Copied in beside the old binary under another name, then renamed over it: a rename in one folder
	# is atomic, so an install cut short leaves the old binary as it was.
	cp "$tmp/${archive%.tar.gz}/dropshelf" "$dir/.dropshelf.new.$$"
	chmod 755 "$dir/.dropshelf.new.$$"
	mv -f "$dir/.dropshelf.new.$$" "$bin"
	echo "Installed dropshelf in $dir"

	found="$(command -v dropshelf 2>/dev/null || true)"
	if [ -z "$found" ]; then
		cli="$bin"
		echo "$dir is not on your PATH. Add it in your shell profile: export PATH=\"$dir:\$PATH\""
	elif [ "$found" != "$bin" ]; then
		cli="$bin"
		echo "Note: $found comes first on your PATH, so \"dropshelf\" runs that one, not this install. Remove it, or put $dir before it."
	else
		cli=dropshelf
	fi
{{- if .Released}}

	# The newest patch of the instance's line, checked against the project's signature. A refusal (no
	# signing key in this build yet, a CI run) leaves the release just installed, which works.
	"$bin" upgrade --instance "$instance" </dev/null || echo "Staying on $version."
{{- end}}

	# Signing in reads from the terminal: under curl | sh, this script's input is the script itself.
	if [ "${DROPSHELF_NO_LOGIN:-}" = 1 ]; then
		hint "$cli"
	elif (: </dev/tty) 2>/dev/null; then
		token_note
		login </dev/tty
	elif [ "${DROPSHELF_LOGIN:-}" = 1 ]; then
		token_note
		login
	else
		hint "$cli"
	fi
}
{{- if .OAuth}}

login() { "$bin" login "$instance"; }
token_note() { :; }
hint() { echo "To sign in, run: $1 login $instance"; }
{{- else}}

login() { "$bin" login "$instance" --token; }
token_note() { echo "Create a personal access token at $instance/tokens, then paste it when asked."; }
hint() { echo "To sign in, run: $1 login $instance --token"; }
{{- end}}

fail() {
	echo "dropshelf install: $*" >&2
	exit 1
}

main "$@"
