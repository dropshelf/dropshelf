#!/bin/sh
# Installs the dropshelf CLI for {{.BaseURL}}, which runs {{.Version}}, and signs in to it.
#
#   curl -fsSL {{.BaseURL}}/install.sh | sh
#
# The CLI comes from the project's releases ({{.Downloads}}), or from the mirror in
# DROPSHELF_DOWNLOAD_URL, and is checked against the release's SHA256SUMS before it is installed. It
# goes into DROPSHELF_INSTALL_DIR, or ~/.local/bin; nothing else on the machine is changed.
# DROPSHELF_NO_LOGIN=1 installs without signing in.
#
# Everything is inside main, called on the last line, so a download cut short runs nothing.

main() {
	set -eu
	instance="{{.BaseURL}}"
	base="${DROPSHELF_DOWNLOAD_URL:-{{.Downloads}}}"
	base="${base%/}"
	dir="${DROPSHELF_INSTALL_DIR:-$HOME/.local/bin}"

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
	where="$base/download/{{.Version}}"
	archive="dropshelf_{{.Version}}_${os}_${arch}.tar.gz"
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
	grep "  $archive\$" "$tmp/SHA256SUMS" >"$tmp/expected" || fail "SHA256SUMS does not list $archive"
	(cd "$tmp" && $sum -c expected >/dev/null 2>&1) || fail "$archive does not match its checksum in SHA256SUMS; nothing was installed"

	tar -xzf "$tmp/$archive" -C "$tmp"
	mkdir -p "$dir"
	mv "$tmp/${archive%.tar.gz}/dropshelf" "$dir/dropshelf"
	chmod 755 "$dir/dropshelf"
	echo "Installed dropshelf in $dir"

	case ":$PATH:" in
	*":$dir:"*) cli=dropshelf ;;
	*)
		cli="$dir/dropshelf"
		echo "$dir is not on your PATH. Add it in your shell profile: export PATH=\"$dir:\$PATH\""
		;;
	esac

{{- if .OAuth}}
	login="$cli login $instance"
{{- else}}
	login="$cli login $instance --token"
{{- end}}
	# Signing in needs the terminal, not this script's input, which is the script itself under curl | sh.
	if [ "${DROPSHELF_NO_LOGIN:-}" != 1 ] && (: </dev/tty) 2>/dev/null; then
{{- if not .OAuth}}
		echo "Create a personal access token at $instance/tokens, then paste it when asked."
{{- end}}
		$login </dev/tty
	else
		echo "To sign in, run: $login"
	fi
}

fail() {
	echo "dropshelf install: $*" >&2
	exit 1
}

main "$@"
