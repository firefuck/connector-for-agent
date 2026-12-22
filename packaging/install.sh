#!/bin/sh
# RelayDesk one-line installer for Linux amd64. Run as the desktop user:
#   curl -fsSL https://github.com/firefuck/connector-for-agent/releases/download/v0.1.0-preview.3/install.sh | sh
#   curl -fsSL .../install.sh | sh -s -- --gateway http://10.20.0.10:8787 --code KODE [--persistent] [--root]
# Downloads a release, verifies SHA256SUMS, pairs when --code is given, then
# starts the connector with the terminal menu. Asks for sudo only when needed.
set -eu

REPO=firefuck/connector-for-agent
gateway='' code='' wg=0 mode=terminal persistent=0 root=0 portable=0
version=${RELAYDESK_VERSION:-}

die() { echo "relaydesk-install: $*" >&2; exit 1; }
usage() {
	cat <<'EOF'
Options:
  --gateway URL       Gateway URL from the dashboard (with --code)
  --code CODE         One-time pairing code (skipped when already paired)
  --wireguard-http    Confirm that an http:// gateway is on your WireGuard network
  --persistent        Hold an agent's session until it releases or you Pause/Stop
  --root              Allow system_exec_root via passwordless sudo (sets it up)
  --window            Use the local window instead of the terminal menu
  --no-start          Install (and pair) only
  --portable          Install the portable binary to ~/.local/bin instead of the DEB
  --version TAG       Release tag (default: newest release, or $RELAYDESK_VERSION)
Without --code and without a saved pairing, the pairing wizard starts.
EOF
}
need_value() { [ $# -ge 2 ] && [ -n "$2" ] || die "$1 needs a value"; }
while [ $# -gt 0 ]; do
	case $1 in
	--gateway) need_value "$@"; gateway=$2; shift 2 ;;
	--code) need_value "$@"; code=$2; shift 2 ;;
	--version) need_value "$@"; version=$2; shift 2 ;;
	--wireguard-http) wg=1; shift ;;
	--persistent) persistent=1; shift ;;
	--root) root=1; shift ;;
	--window) mode=window; shift ;;
	--no-start) mode=none; shift ;;
	--portable) portable=1; shift ;;
	-h | --help) usage; exit 0 ;;
	*) die "unknown option: $1 (see --help)" ;;
	esac
done

[ "$(uname -s)" = Linux ] || die "Linux only; on Windows use packaging/install.ps1"
[ "$(uname -m)" = x86_64 ] || die "only amd64 builds are published"
[ "$(id -u)" -ne 0 ] || [ -z "${SUDO_USER:-}" ] || die "do not run this with sudo; run it as your desktop user"
[ -n "$code" ] && [ -z "$gateway" ] && die "--code needs --gateway"
command -v sha256sum >/dev/null || die "sha256sum is required"
# HTTPS only, also across redirects; a loopback mirror may use http (below).
proto='=https'
if command -v curl >/dev/null; then
	fetch() { curl -fsSL --proto "$proto" --tlsv1.2 --retry 3 -o "$2" "$1"; }
	fetch_text() { curl -fsSL --proto '=https' --tlsv1.2 --retry 3 "$1"; }
elif command -v wget >/dev/null; then
	fetch() { wget -q -O "$2" "$1"; }
	fetch_text() { wget -q -O - "$1"; }
else
	die "curl or wget is required"
fi
as_root() { if [ "$(id -u)" -eq 0 ]; then "$@"; else sudo "$@"; fi; }

if [ -z "$version" ]; then
	version=$(fetch_text "https://api.github.com/repos/$REPO/releases?per_page=1" |
		sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)
	[ -n "$version" ] || die "could not find the newest release; pass --version TAG"
fi
# The tag becomes part of a URL path; reject anything but tag characters.
case $version in
-* | *..* | *[!0-9A-Za-z._+-]*) die "invalid release tag: $version" ;;
esac
# RELAYDESK_DOWNLOAD_BASE points at a mirror holding the same release files.
# SHA256SUMS comes from the same place, so the transport must be trusted.
base=${RELAYDESK_DOWNLOAD_BASE:-"https://github.com/$REPO/releases/download/$version"}
case $base in
https://*) ;;
http://127.0.0.1[:/]* | http://localhost[:/]* | "http://[::1]"[:/]*) proto='=http,https' ;;
*) die "RELAYDESK_DOWNLOAD_BASE must be an https:// URL or a loopback http:// mirror" ;;
esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT TERM
fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || die "release $version not found"
asset=$(sed -n 's/^[0-9a-f]\{64\}  \(relaydesk_[0-9A-Za-z.~+-]*_amd64\.deb\)$/\1/p' "$tmp/SHA256SUMS" | head -n 1)
if [ "$portable" -eq 1 ] || [ -z "$asset" ] || ! command -v apt-get >/dev/null; then
	asset=relaydesk-linux-amd64
	portable=1
fi
echo "Downloading RelayDesk $version ($asset)..."
fetch "$base/$asset" "$tmp/$asset" || die "asset $asset missing from $version"
(cd "$tmp" && grep "  $asset\$" SHA256SUMS | sha256sum -c --quiet -) || die "checksum mismatch for $asset"

if [ "$portable" -eq 1 ]; then
	chmod 0755 "$tmp/$asset"
	"$tmp/$asset" connector --help 2>&1 | grep -q -- '-terminal' ||
		die "release $version predates the terminal menu; pass --version with a newer release"
	dir="$HOME/.local/bin"
	mkdir -p "$dir"
	install -m 0755 "$tmp/$asset" "$dir/relaydesk"
	for notice in LICENSE NOTICE THIRD_PARTY_NOTICES.md; do
		fetch "$base/$notice" "$dir/relaydesk-$notice" 2>/dev/null || true
	done
	bin="$dir/relaydesk"
	echo "Installed $bin (portable: desktop tools such as xdotool must be installed separately)."
else
	echo "Installing the DEB package with its desktop dependencies (sudo)..."
	as_root apt-get install -y --reinstall "$tmp/$asset"
	bin=/usr/bin/relaydesk
fi
"$bin" connector --help 2>&1 | grep -q -- '-terminal' ||
	die "release $version predates the terminal menu; pass --version with a newer release"

config="${XDG_CONFIG_HOME:-$HOME/.config}/relaydesk/connector.json"
if [ -n "$code" ]; then
	if [ -f "$config" ]; then
		echo "Already paired ($config); the new code was not used."
	else
		case $gateway in
		http://127.0.0.1* | http://localhost* | "http://[::1]"* | https://*) ;;
		http://*)
			if [ "$wg" -eq 0 ]; then
				printf 'Is %s on your trusted WireGuard network? (yes/no): ' "$gateway" >/dev/tty
				read -r answer </dev/tty
				[ "$answer" = yes ] || die "use an https:// gateway or confirm with yes"
				wg=1
			fi
			;;
		esac
		set -- pair --gateway "$gateway"
		[ "$wg" -eq 1 ] && set -- "$@" --wireguard-http
		RELAYDESK_PAIR_CODE=$code "$bin" "$@"
	fi
fi

if [ "$root" -eq 1 ] && [ "$(id -u)" -ne 0 ] && ! sudo -n true 2>/dev/null; then
	echo "Setting up passwordless sudo for $(id -un) (sudo asks your password once)..."
	sudo "$bin" sudoers --op enable
fi

[ "$mode" = none ] && { echo "Done. Start with: $bin connector --terminal"; exit 0; }
[ -f "$config" ] || exec "$bin" </dev/tty
set -- connector
[ "$mode" = terminal ] && set -- "$@" --terminal
[ "$persistent" -eq 1 ] && set -- "$@" --persistent
[ "$root" -eq 1 ] && set -- "$@" --root
trap - EXIT INT TERM
rm -rf "$tmp"
exec "$bin" "$@" </dev/tty
