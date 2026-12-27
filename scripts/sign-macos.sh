#!/usr/bin/env bash

set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/release-build.sh
. "$script_dir/release-build.sh"

TEAM_ID=73D5UVY728
DEFAULT_IDENTITY="Developer ID Application: YuLei Liao (${TEAM_ID})"
DEFAULT_IDENTIFIER=io.github.dualface.kander
CHECK_IDENTIFIER=io.github.dualface.kander.signtest
SESSION=kander-release-sign
CONNECT_TIMEOUT=8
ARCHES=(arm64 amd64)

usage() {
	cat >&2 <<EOF
usage: scripts/sign-macos.sh [options] --version <version> <dir>
       scripts/sign-macos.sh --check

  <dir>            directory with kander-darwin-arm64.tar.gz,
                   kander-darwin-amd64.tar.gz and their checksums.txt; both
                   archives are signed and notarized, checksums.txt is not.
                   With the release identifier, both must be the ones that the
                   Release workflow built for tag v<version>

options:
  --check          test signing and notary access without submitting
  --version V      kander version written to Kander.app, without the leading v
  --identifier ID  code signing identifier (default: ${DEFAULT_IDENTIFIER};
                   use another one only for tests)
  -h, --help       show this message

environment:
  KANDER_SIGN_HOST      macOS host to sign on, [user@]host for ssh (required).
                        A user must be logged in to its desktop.
  KANDER_NOTARY_PROFILE notarytool keychain profile name on that desktop (required)
  KANDER_SIGN_IDENTITY  signing identity
                        (default: ${DEFAULT_IDENTITY})
EOF
	exit 2
}

log() {
	printf 'sign-macos: %s\n' "$*" >&2
}

check=0
version=
identifier=
dir=
while [ $# -gt 0 ]; do
	case "$1" in
	--check) check=1 ;;
	--version)
		shift
		[ $# -gt 0 ] || die "--version needs a value"
		version="$1"
		;;
	--identifier)
		shift
		[ $# -gt 0 ] || die "--identifier needs a value"
		identifier="$1"
		;;
	-h | --help) usage ;;
	-*) die "unknown option: $1" ;;
	*)
		[ -z "$dir" ] || die "unexpected extra argument: $1"
		dir="$1"
		;;
	esac
	shift
done

host="${KANDER_SIGN_HOST-}"
[ -n "$host" ] || die "KANDER_SIGN_HOST is not set; name the macOS signing host, for example KANDER_SIGN_HOST=user@host"
[[ "$host" =~ ^([A-Za-z0-9_][A-Za-z0-9._-]*@)?[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || die "KANDER_SIGN_HOST must look like [user@]host"
identity="${KANDER_SIGN_IDENTITY:-$DEFAULT_IDENTITY}"
[[ "$identity" =~ ^[A-Za-z0-9][A-Za-z0-9\ .:\(\)_-]*$ ]] || die "KANDER_SIGN_IDENTITY contains unsupported characters"

profile="${KANDER_NOTARY_PROFILE-}"
[ -n "$profile" ] || die "KANDER_NOTARY_PROFILE is not set; name a notarytool keychain profile on the signing host"
[[ "$profile" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || die "KANDER_NOTARY_PROFILE contains unsupported characters"

session_timeout=3600
if [ "$check" -eq 1 ]; then
	session_timeout=180
	[ -z "$dir$version$identifier" ] || die "--check takes no other arguments"
	identifier="$CHECK_IDENTIFIER"
else
	[ -n "$dir" ] || usage
	[ -d "$dir" ] || die "no such directory: $dir"
	[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[a-z]+\.[0-9]+)?$ ]] || die "--version must look like 2.0.0 or 2.0.0-beta.1, got: ${version:-<none>}"
	identifier="${identifier:-$DEFAULT_IDENTIFIER}"
	[[ "$identifier" =~ ^[A-Za-z0-9]+([.-][A-Za-z0-9]+)*$ ]] || die "--identifier contains unsupported characters"
fi

for tool in ssh scp tar gzip awk; do
	command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done

ssh_options=(-o BatchMode=yes -o "ConnectTimeout=$CONNECT_TIMEOUT" -o ServerAliveInterval=15)

remote_bash() {
	local script="$1" command='bash -s --' argument
	shift
	for argument in "$@"; do
		command+=" $(printf '%q' "$argument")"
	done
	# shellcheck disable=SC2029
	printf '%s\n' "$script" | ssh "${ssh_options[@]}" "$host" "$command"
}

# shellcheck disable=SC2016
find_tmux='
tmux="$(command -v tmux || true)"
for candidate in /opt/homebrew/bin/tmux /usr/local/bin/tmux; do
	if [ -z "$tmux" ] && [ -x "$candidate" ]; then tmux="$candidate"; fi
done
[ -n "$tmux" ] || { echo "tmux is not installed on the signing host" >&2; exit 1; }
'

# shellcheck disable=SC2016
ensure_session_script='
set -euo pipefail
session="$1"
marker=KANDER_SIGN_SESSION_ORIGIN
'"$find_tmux"'
from_desktop() {
	[ "$("$tmux" show-environment -t "=$session" "$marker" 2>/dev/null || true)" = "$marker=gui" ]
}
if "$tmux" has-session -t "=$session" 2>/dev/null; then
	from_desktop && exit 0
	echo "tmux session $session was not created from the desktop login, so it cannot use the login keychain; close it on the signing host: $tmux kill-session -t \"=$session\"" >&2
	exit 1
fi
create="$(printf "%q " "$tmux" new-session -d -s "$session" -n _hold -- /bin/sh -c "while sleep 3600; do :; done"); $(printf "%q " "$tmux" set-environment -t "=$session" "$marker" gui)"
command="exec /bin/bash -c $(printf "%q" "$create")"
window="$(osascript -e "on run argv" -e "tell application \"Terminal\"" \
	-e "set t to do script (item 1 of argv)" \
	-e "repeat with w in windows" -e "repeat with tb in tabs of w" \
	-e "if contents of tb is equal to t then return id of w" \
	-e "end repeat" -e "end repeat" -e "end tell" -e "end run" "$command")" || {
	echo "could not create tmux session $session from the desktop login (nobody is logged in, or Terminal automation is not allowed); run this in a terminal on the desktop of the signing host:" >&2
	printf "  %s\n" "$command" >&2
	exit 1
}
for _ in $(seq 1 40); do
	from_desktop && break
	sleep 0.5
done
from_desktop || { echo "tmux session $session did not start on the desktop of the signing host" >&2; exit 1; }
for _ in $(seq 1 10); do
	state="$(osascript -e "on run argv" -e "tell application \"Terminal\"" \
		-e "set w to window id ((item 1 of argv) as integer)" \
		-e "if busy of w then return \"busy\"" -e "close w" \
		-e "end tell" -e "return \"closed\"" -e "end run" "$window" 2>/dev/null || true)"
	[ "$state" = busy ] || break
	sleep 0.5
done
'

# shellcheck disable=SC2016
run_script='
set -euo pipefail
session="$1" window="$2" run_dir="$3" timeout="$4"
'"$find_tmux"'
"$tmux" new-window -d -t "=$session:" -n "$window" -- /bin/bash "$run_dir/worker.sh" "$run_dir"
deadline=$(($(date +%s) + timeout))
while [ ! -f "$run_dir/status" ]; do
	if [ "$(date +%s)" -ge "$deadline" ]; then
		cat "$run_dir/log" >&2 || true
		echo "signing and notarization did not finish within ${timeout}s" >&2
		exit 1
	fi
	sleep 1
done
cat "$run_dir/log" >&2
[ "$(cat "$run_dir/status")" = 0 ]
'

# shellcheck disable=SC2016
cleanup_script='
session="$1" window="$2" run_dir="$3"
'"$find_tmux"'
"$tmux" kill-window -t "=$session:=$window" 2>/dev/null
rm -rf -- "$run_dir"
'

write_worker() {
	printf '#!/bin/bash\nidentity=%q\nidentifier=%q\nteam=%q\ncheck=%q\nshort_version=%q\nprofile=%q\n' \
		"$identity" "$identifier" "$TEAM_ID" "$check" "$version" "$profile"
	cat <<'WORKER'
set -euo pipefail
run_dir="$1"
exec >"$run_dir/log" 2>&1
finish() {
	local code=$?
	printf '%s\n' "$code" >"$run_dir/status.tmp"
	mv "$run_dir/status.tmp" "$run_dir/status"
}
trap finish EXIT
umask 022

fail() {
	printf 'error: %s\n' "$*"
	exit 1
}

sign() {
	codesign --force --sign "$identity" --identifier "$identifier" --timestamp --options runtime "$1" ||
		fail "codesign failed for $1"
}

verify() {
	local path="$1" display
	codesign --verify --strict "$path" || fail "the signature of $path is not valid"
	display="$(codesign --display --verbose=4 "$path" 2>&1)" || fail "cannot read the signature of $path"
	grep -Fxq "TeamIdentifier=$team" <<<"$display" || fail "$path is not signed by team $team"
	grep -Fxq "Identifier=$identifier" <<<"$display" || fail "the identifier of $path is not $identifier"
	grep -Eq '^Authority=Developer ID Application: ' <<<"$display" || fail "$path is not signed with a Developer ID Application certificate"
	grep -Eq '^Timestamp=.*[0-9]' <<<"$display" || fail "the signature of $path has no secure timestamp"
	grep -Eq 'flags=0x[0-9a-fA-F]+\(([^,)]*,)*runtime[,)]' <<<"$display" || fail "$path lacks Hardened Runtime"
	printf 'verified %s\n' "${path#"$run_dir"/}"
}

for tool in codesign xcrun timeout jq zip tar gzip shasum; do
	command -v "$tool" >/dev/null || fail "missing required signing host tool: $tool"
done
for tool in notarytool stapler; do
	xcrun --find "$tool" >/dev/null 2>&1 || fail "missing Xcode tool: $tool"
done

if [ "$check" -eq 1 ]; then
	cp /usr/bin/true "$run_dir/probe"
	chmod 755 "$run_dir/probe"
	sign "$run_dir/probe"
	verify "$run_dir/probe"
	timeout -k 5s 60s xcrun notarytool history --keychain-profile "$profile" --output-format json 2>/dev/null |
		jq -es 'length == 1 and (.[0].history | type == "array")' >/dev/null 2>&1 ||
		fail "notarytool history failed; check KANDER_NOTARY_PROFILE in the desktop keychain and Apple connectivity"
	exit 0
fi

digest() {
	local sum
	sum="$(shasum -a 256 <"$1")" || return 1
	sum="${sum%% *}"
	[[ "$sum" =~ ^[0-9a-f]{64}$ ]] || return 1
	printf '%s' "$sum"
}

notarize() {
	local archive="$run_dir/$arch.zip" result="$run_dir/$arch.json" id code=0
	(cd "$stage" && zip -qr "$archive" kander Kander.app) || fail "$arch: cannot create submission ZIP"
	timeout -k 10s 1500s xcrun notarytool submit "$archive" --keychain-profile "$profile" \
		--wait --timeout 20m --output-format json >"$result" 2>/dev/null || code=$?
	id="$(jq -ers 'select(length == 1) | .[0].id | strings |
		select(test("\\A[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}\\z"))' "$result" 2>/dev/null)" || id=
	if [ -n "$id" ]; then printf '%s submission %s\n' "$arch" "$id"; fi
	[ "$code" = 0 ] || fail "$arch: notarytool submit failed or timed out (exit $code)"
	[ -n "$id" ] || fail "$arch: invalid notarytool JSON or missing submission ID"
	jq -e '.status == "Accepted"' "$result" >/dev/null 2>&1 ||
		fail "$arch: notarytool status missing or not Accepted"
	printf '%s Accepted id=%s kander-sha256=%s\n' "$arch" "$id" "$submitted_sha"
	timeout -k 5s 120s xcrun stapler staple "$stage/Kander.app" >/dev/null 2>&1 ||
		fail "$arch: stapler staple failed"
}

write_info_plist() {
	cat <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>en</string>
	<key>CFBundleExecutable</key>
	<string>kander</string>
	<key>CFBundleIdentifier</key>
	<string>$identifier</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>Kander</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>$short_version</string>
	<key>CFBundleVersion</key>
	<string>${short_version%%-*}</string>
	<key>LSBackgroundOnly</key>
	<true/>
</dict>
</plist>
PLIST
}

mkdir "$run_dir/out"
for arch in arm64 amd64; do
	stage="$run_dir/stage/$arch"
	mkdir -p "$stage/Kander.app/Contents/MacOS"
	cp "$run_dir/in/kander-$arch" "$stage/kander"
	cp "$run_dir/in/kander-$arch" "$stage/Kander.app/Contents/MacOS/kander"
	chmod 755 "$stage/kander" "$stage/Kander.app/Contents/MacOS/kander"
	write_info_plist >"$stage/Kander.app/Contents/Info.plist"
	sign "$stage/kander"
	sign "$stage/Kander.app"
	verify "$stage/kander"
	verify "$stage/Kander.app"
	submitted_sha="$(digest "$stage/kander")" || fail "$arch: cannot hash signed kander"
	notarize

	archive="$run_dir/out/$arch.tar.gz"
	unpacked="$run_dir/verify/$arch"
	COPYFILE_DISABLE=1 tar --no-xattrs --format=ustar -cf - -C "$stage" kander Kander.app | gzip -n >"$archive"
	mkdir -p "$unpacked"
	tar -xzf "$archive" -C "$unpacked"
	verify "$unpacked/Kander.app"
	timeout -k 5s 120s xcrun stapler validate "$unpacked/Kander.app" >/dev/null 2>&1 ||
		fail "$arch: stapler validate failed after extraction"
	verify "$unpacked/kander"
	final_sha="$(digest "$unpacked/kander")" || fail "$arch: cannot hash extracted kander"
	[ "$final_sha" = "$submitted_sha" ] || fail "$arch: kander differs from the notarized input"
	timeout -k 5s 120s codesign --verify --strict --check-notarization -R='notarized' "$unpacked/kander" >/dev/null 2>&1 ||
		fail "$arch: online notarization check failed for kander"
	printf '%s verified stapled app and online kander ticket\n' "$arch"
done
(cd "$run_dir/out" && shasum -a 256 arm64.tar.gz amd64.tar.gz >sha256.txt)
WORKER
}

workdir="$(mktemp -d)"
remote_dir=
window="sign-$$-$RANDOM"
cleanup() {
	local arch
	if [ -n "$remote_dir" ]; then
		remote_bash "$cleanup_script" "$SESSION" "$window" "$remote_dir" >/dev/null 2>&1 ||
			log "could not clean up $remote_dir on $host"
	fi
	if [ "$check" -eq 0 ]; then
		for arch in "${ARCHES[@]}"; do rm -f -- "$dir/.kander-darwin-$arch.tar.gz.signed"; done
	fi
	rm -rf -- "$workdir"
}
trap cleanup EXIT

if [ "$check" -eq 0 ]; then
	mkdir "$workdir/in"
	[ -f "$dir/checksums.txt" ] || die "no such file: $dir/checksums.txt"
	for arch in "${ARCHES[@]}"; do
		name="kander-darwin-$arch.tar.gz"
		[ -f "$dir/$name" ] || die "no such file: $dir/$name"
		check_package "$dir" "$dir/checksums.txt" "$name"
		[ "$(tar -tzf "$dir/$name")" = kander ] || die "$name must contain exactly one file named kander"
		mkdir "$workdir/$arch"
		tar -xzf "$dir/$name" -C "$workdir/$arch"
		if [ ! -f "$workdir/$arch/kander" ] || [ -L "$workdir/$arch/kander" ]; then
			die "kander in $name is not a regular file"
		fi
		mv "$workdir/$arch/kander" "$workdir/in/kander-$arch"
	done
	if [ "$identifier" = "$DEFAULT_IDENTIFIER" ]; then
		for tool in gh git; do
			command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
		done
		log "comparing the archives with the build of v$version"
		download_build "v$version" "$workdir/build"
		for arch in "${ARCHES[@]}"; do
			name="kander-darwin-$arch.tar.gz"
			built="$(sha_for "$workdir/build/checksums.txt" "$name")" || exit 1
			given="$(sha256_of "$dir/$name")" || die "could not hash $name"
			[ "$given" = "$built" ] || die "$name is not the archive built for v$version; $DEFAULT_IDENTIFIER signs only that one, use --identifier for tests"
		done
	fi
fi
write_worker >"$workdir/worker.sh"

log "preparing the signing session on $host"
remote_bash "$ensure_session_script" "$SESSION" || die "the signing session on $host is not available"
# shellcheck disable=SC2016
created="$(remote_bash 'umask 077; dir="$(mktemp -d /tmp/kander-sign.XXXXXX)" && mkdir "$dir/in" && printf "%s\n" "$dir"')" ||
	die "could not create a temporary directory on $host"
[[ "$created" =~ ^/tmp/kander-sign\.[A-Za-z0-9]+$ ]] || die "unexpected temporary directory on $host"
remote_dir="$created"

scp -q "${ssh_options[@]}" "$workdir/worker.sh" "$host:$remote_dir/worker.sh" || die "could not copy the signing script to $host"
if [ "$check" -eq 0 ]; then
	for arch in "${ARCHES[@]}"; do
		scp -q "${ssh_options[@]}" "$workdir/in/kander-$arch" "$host:$remote_dir/in/kander-$arch" || die "could not copy kander-$arch to $host"
	done
fi

log "signing on $host as $identifier; if a keychain dialog opens on its desktop, answer it there"
if ! remote_bash "$run_script" "$SESSION" "$window" "$remote_dir" "$session_timeout"; then
	[ "$check" -eq 1 ] || die "signing or notarization on $host failed; the local archives are unchanged"
	die "signing and notarization preflight failed on $host"
fi

if [ "$check" -eq 1 ]; then
	log "signing and notarization preflight succeeded on $host"
	exit 0
fi

mkdir "$workdir/out"
scp -q "${ssh_options[@]}" "$host:$remote_dir/out/sha256.txt" "$workdir/out/sha256.txt" || die "could not fetch the signed files from $host"
for arch in "${ARCHES[@]}"; do
	scp -q "${ssh_options[@]}" "$host:$remote_dir/out/$arch.tar.gz" "$workdir/out/$arch.tar.gz" || die "could not fetch the signed files from $host"
	want="$(sha_for "$workdir/out/sha256.txt" "$arch.tar.gz")" || die "$host reported no checksum for $arch.tar.gz"
	got="$(sha256_of "$workdir/out/$arch.tar.gz")" || die "could not hash $arch.tar.gz"
	[ "$got" = "$want" ] || die "$arch.tar.gz changed on the way from $host"
	mv "$workdir/out/$arch.tar.gz" "$dir/.kander-darwin-$arch.tar.gz.signed"
done
for arch in "${ARCHES[@]}"; do
	mv -f -- "$dir/.kander-darwin-$arch.tar.gz.signed" "$dir/kander-darwin-$arch.tar.gz"
	log "signed and notarized kander-darwin-$arch.tar.gz"
done
