#!/usr/bin/env bash

set -euo pipefail

REPO_SLUG=dualface/kander
WINGET_UPSTREAM=microsoft/winget-pkgs
WINGET_FORK=dualface/winget-pkgs
STABLE_PACKAGE_ID=Dualface.Kander
BETA_PACKAGE_ID=Dualface.Kander.Beta
STABLE_PACKAGE_PATH=manifests/d/Dualface/Kander
BETA_PACKAGE_PATH=manifests/d/Dualface/Kander/Beta
ZIP_AMD64=kander-windows-amd64.zip
ZIP_ARM64=kander-windows-arm64.zip
MANIFEST_VERSION=1.10.0
MAX_PR_FILES=20

skip_wait=0
dry_run=0
checksums_file=
release_date=
existing_tree=

usage() {
	cat >&2 <<EOF
usage: scripts/sync-winget.sh [options] <version>

  <version>      release tag: v2.Y.Z, or v2.Y.Z-(alpha|beta|rc).N

options:
  --skip-wait      do not wait for checksums.txt on the GitHub Release
  --dry-run        print the manifest path and the manifests on stdout; do not
                   fork, push, or open or update a PR
  --checksums F    read checksums from local file F instead of the release
  --release-date D YYYY-MM-DD for ReleaseDate (default: the GitHub Release day)
  --existing-tree DIR
                   with --dry-run: also print the PR kind that a winget-pkgs
                   checkout at DIR would give (pr_kind: New package|New version)
  -h, --help       show this message
EOF
	exit 2
}

die() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

step() {
	printf '\n==> %s\n' "$*" >&2
}

version=
while [ $# -gt 0 ]; do
	case "$1" in
	--skip-wait) skip_wait=1 ;;
	--dry-run) dry_run=1 ;;
	--checksums)
		shift
		[ $# -gt 0 ] || die "--checksums needs a file path"
		checksums_file="$1"
		;;
	--release-date)
		shift
		[ $# -gt 0 ] || die "--release-date needs YYYY-MM-DD"
		release_date="$1"
		;;
	--existing-tree)
		shift
		[ $# -gt 0 ] || die "--existing-tree needs a directory"
		existing_tree="$1"
		;;
	-h | --help) usage ;;
	-*) die "unknown option: $1" ;;
	*)
		[ -n "$version" ] && die "unexpected extra argument: $1"
		version="$1"
		;;
	esac
	shift
done

[ -n "$version" ] || usage

if ! [[ "$version" =~ ^v2\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-(alpha|beta|rc)\.(0|[1-9][0-9]*))?$ ]]; then
	die "version must look like v2.1.0 or v2.1.0-beta.3, got: $version"
fi
bare_version="${version#v}"
if [ -n "$existing_tree" ] && [ "$dry_run" -ne 1 ]; then
	die "--existing-tree needs --dry-run"
fi

if [[ "$version" == *-* ]]; then
	prerelease=1
	PACKAGE_ID=$BETA_PACKAGE_ID
	PACKAGE_PATH=$BETA_PACKAGE_PATH
	PACKAGE_NAME="Kander Beta"
	MONIKER=kander-beta
	PACKAGE_VERSION_PATTERN='\A[0-9]+[.][0-9]+[.][0-9]+-(alpha|beta|rc)[.][0-9]+\z'
else
	prerelease=0
	PACKAGE_ID=$STABLE_PACKAGE_ID
	PACKAGE_PATH=$STABLE_PACKAGE_PATH
	PACKAGE_NAME=Kander
	MONIKER=kander
	PACKAGE_VERSION_PATTERN='\A[0-9]+[.][0-9]+[.][0-9]+\z'
fi

package_kind() {
	local dir="$1/${PACKAGE_PATH}" entry name
	if [ -d "$dir" ]; then
		for entry in "$dir"/*/; do
			[ -d "$entry" ] || continue
			name="$(basename "$entry")"
			if [ "$prerelease" -eq 0 ] && [ "$name" = Beta ]; then
				continue
			fi
			printf 'New version'
			return
		done
	fi
	printf 'New package'
}

for tool in git awk; do
	command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done
need_gh=1
if [ -n "$checksums_file" ] && [ "$dry_run" -eq 1 ]; then
	need_gh=0
fi
if [ "$need_gh" -eq 1 ]; then
	command -v gh >/dev/null 2>&1 || die "missing required tool: gh"
	gh auth status >/dev/null 2>&1 || die "gh is not authenticated; run: gh auth login"
fi

if [ "$dry_run" -ne 1 ]; then
	command -v jq >/dev/null 2>&1 || die "missing required tool: jq"
fi

repo_root="$(git rev-parse --show-toplevel 2>/dev/null)" || die "not inside a git repository"
cd "$repo_root"

workdir=
cleanup() {
	[ -n "$workdir" ] && [ -d "$workdir" ] && rm -rf "$workdir"
}
trap cleanup EXIT

workdir="$(mktemp -d)"

if [ -n "$checksums_file" ]; then
	[ -f "$checksums_file" ] || die "no such checksums file: $checksums_file"
	cp "$checksums_file" "$workdir/checksums.txt"
elif [ "$skip_wait" -eq 1 ]; then
	step "reading checksums.txt from $version"
	draft="$(gh release view "$version" --repo "$REPO_SLUG" --json isDraft --jq .isDraft)" || die "release $version does not exist"
	[ "$draft" = false ] || die "release $version is a draft; publish it first"
	gh release download "$version" --repo "$REPO_SLUG" --pattern checksums.txt --dir "$workdir"
else
	step "waiting for release assets"
	deadline=$(($(date +%s) + 1200))
	while :; do
		if gh release view "$version" --repo "$REPO_SLUG" --json isDraft,assets \
			--jq 'select(.isDraft == false) | [.assets[].name] | index("checksums.txt")' 2>/dev/null | grep -q '^[0-9]'; then
			printf 'release %s is published with checksums.txt\n' "$version" >&2
			break
		fi
		if [ "$(date +%s)" -ge "$deadline" ]; then
			die "timed out waiting for $version; check: gh run list --repo $REPO_SLUG"
		fi
		printf '  not published yet, retrying in 15s...\n' >&2
		sleep 15
	done
	gh release download "$version" --repo "$REPO_SLUG" --pattern checksums.txt --dir "$workdir"
fi

sha_for() {
	local name="$1" sha
	sha="$(awk -v want="$name" '
		$2 == want || $2 == "*" want {
			if (found++) exit 2
			value = $1
		}
		END {
			if (found == 1) print value
			else exit 1
		}' "$workdir/checksums.txt")" || die "expected exactly one checksum for $name in checksums.txt"
	[[ "$sha" =~ ^[0-9a-fA-F]{64}$ ]] || die "invalid checksum for $name in checksums.txt"
	printf '%s' "$sha" | tr '[:lower:]' '[:upper:]'
}

sha_amd64="$(sha_for "$ZIP_AMD64")"
sha_arm64="$(sha_for "$ZIP_ARM64")"
printf '  %s  %s\n' "$ZIP_AMD64" "$sha_amd64" "$ZIP_ARM64" "$sha_arm64" >&2

if [ -z "$release_date" ]; then
	if command -v gh >/dev/null 2>&1 && gh auth status >/dev/null 2>&1; then
		release_date="$(gh release view "$version" --repo "$REPO_SLUG" --json publishedAt --jq '.publishedAt[0:10]')" ||
			release_date=
	fi
	[ -n "$release_date" ] || release_date="$(date -u +%Y-%m-%d)"
fi
if ! printf '%s' "$release_date" | grep -Eq '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'; then
	die "release date must look like 2026-09-16, got: $release_date"
fi

asset_base="https://github.com/${REPO_SLUG}/releases/download/${version}"
release_notes_line=
if [ "$prerelease" -eq 1 ]; then
	release_notes_line="ReleaseNotes: Prerelease build of Kander 2.x. Stable releases are published as ${STABLE_PACKAGE_ID}.
"
fi
manifest_dir="$workdir/manifests"
mkdir -p "$manifest_dir"

cat >"$manifest_dir/${PACKAGE_ID}.yaml" <<EOF
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.version.${MANIFEST_VERSION}.schema.json
PackageIdentifier: ${PACKAGE_ID}
PackageVersion: ${bare_version}
DefaultLocale: en-US
ManifestType: version
ManifestVersion: ${MANIFEST_VERSION}
EOF

cat >"$manifest_dir/${PACKAGE_ID}.installer.yaml" <<EOF
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.installer.${MANIFEST_VERSION}.schema.json
PackageIdentifier: ${PACKAGE_ID}
PackageVersion: ${bare_version}
InstallerType: zip
NestedInstallerType: portable
NestedInstallerFiles:
  - RelativeFilePath: kander.exe
    PortableCommandAlias: kander
UpgradeBehavior: install
ReleaseDate: ${release_date}
Installers:
  - Architecture: x64
    InstallerUrl: ${asset_base}/${ZIP_AMD64}
    InstallerSha256: ${sha_amd64}
  - Architecture: arm64
    InstallerUrl: ${asset_base}/${ZIP_ARM64}
    InstallerSha256: ${sha_arm64}
ManifestType: installer
ManifestVersion: ${MANIFEST_VERSION}
EOF

cat >"$manifest_dir/${PACKAGE_ID}.locale.en-US.yaml" <<EOF
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.defaultLocale.${MANIFEST_VERSION}.schema.json
PackageIdentifier: ${PACKAGE_ID}
PackageVersion: ${bare_version}
PackageLocale: en-US
Publisher: dualface
PublisherUrl: https://github.com/dualface
PublisherSupportUrl: https://github.com/dualface/kander/issues
Author: dualface
PackageName: ${PACKAGE_NAME}
PackageUrl: https://github.com/dualface/kander
License: MIT
LicenseUrl: https://github.com/dualface/kander/blob/main/LICENSE
Copyright: Copyright (c) 2026 dualface
ShortDescription: Kanban orchestration for multiple AI coding agents
Description: Kander runs rule-driven parallel development across multiple AI coding agents, with built-in independent review and delivery gates.
Moniker: ${MONIKER}
Tags:
  - ai
  - agent
  - cli
  - kanban
  - orchestration
InstallationNotes: Run kander once to finish setup; the installer wizard starts on its first launch.
${release_notes_line}ReleaseNotesUrl: https://github.com/${REPO_SLUG}/releases/tag/${version}
ManifestType: defaultLocale
ManifestVersion: ${MANIFEST_VERSION}
EOF

if [ "$dry_run" -eq 1 ]; then
	step "manifests that would be submitted to $WINGET_UPSTREAM"
	printf 'path: %s/%s\n' "$PACKAGE_PATH" "$bare_version"
	if [ -n "$existing_tree" ]; then
		[ -d "$existing_tree" ] || die "no such directory: $existing_tree"
		printf 'pr_kind: %s\n' "$(package_kind "$existing_tree")"
	fi
	for file in "$manifest_dir"/*.yaml; do
		printf '\n----- %s -----\n' "$(basename "$file")"
		cat "$file"
	done
	exit 0
fi

pr_body="$(
	cat <<EOF
This PR adds portable WinGet manifests for kander ${bare_version}.

- Installers: GitHub Release \`${ZIP_AMD64}\` (x64) and \`${ZIP_ARM64}\` (arm64)
- Each zip holds a single self-contained \`kander.exe\`, exposed as the \`kander\` command

Checksums: https://github.com/${REPO_SLUG}/releases/download/${version}/checksums.txt
EOF
)"

step "looking for an open pull request for $PACKAGE_ID"
gh api graphql -f query="{user(login:\"${WINGET_FORK%%/*}\"){pullRequests(states:OPEN,first:100,orderBy:{field:CREATED_AT,direction:DESC}){nodes{number url title body headRefName headRefOid headRepository{nameWithOwner} baseRepository{nameWithOwner} files(first:${MAX_PR_FILES}){totalCount nodes{path}}}}}}" \
	>"$workdir/query.json" || die "could not query the open pull requests of ${WINGET_FORK%%/*}"
jq -e --arg upstream "$WINGET_UPSTREAM" --arg fork "$WINGET_FORK" --arg prefix "${PACKAGE_ID}-" '
	.data.user.pullRequests.nodes | map(select(
		.baseRepository.nameWithOwner == $upstream
		and .headRepository.nameWithOwner == $fork
		and (.headRefName | startswith($prefix) and (ltrimstr($prefix) | test("\\A[0-9]")))
	))' "$workdir/query.json" >"$workdir/prs.json" || die "could not read the open pull requests of ${WINGET_FORK%%/*}"

pr_field() {
	jq -r ".[0].$1" "$workdir/prs.json"
}

pr_number=
pr_version=
case "$(jq length "$workdir/prs.json")" in
0)
	branch="${PACKAGE_ID}-${bare_version}"
	;;
1)
	pr_number="$(pr_field number)"
	pr_url="$(pr_field url)"
	branch="$(pr_field headRefName)"
	expected_oid="$(pr_field headRefOid)"
	pr_version="$(jq -r --arg dir "${PACKAGE_PATH}/" --arg pattern "$PACKAGE_VERSION_PATTERN" '
		.[0].files
		| if .totalCount == (.nodes | length) then [.nodes[].path] else [] end
		| map(if startswith($dir) then ltrimstr($dir) | split("/") else [] end)
		| map(if length > 1 then .[0] else "" end)
		| unique
		| if length == 1 and (.[0] | test($pattern)) then .[0] else "" end
	' "$workdir/prs.json")"
	[ -n "$pr_version" ] ||
		die "$pr_url does not change exactly one version directory of $PACKAGE_ID with at most $MAX_PR_FILES files; fix or close it, then run this again"
	newer="$(jq -nr --arg open "$pr_version" --arg this "$bare_version" '
		def key: [scan("[0-9]+|[a-z]+") | tonumber? // .];
		($open | key) > ($this | key)')"
	[ "$newer" = false ] || die "$pr_url already submits $pr_version, which is newer than $bare_version"
	printf 'updating %s (version %s)\n' "$pr_url" "$pr_version" >&2
	;;
*)
	jq -r '.[].url' "$workdir/prs.json" >&2
	die "more than one open pull request for $PACKAGE_ID; close all but one, then run this again"
	;;
esac

step "preparing $WINGET_FORK"
if ! gh repo view "$WINGET_FORK" >/dev/null 2>&1; then
	gh repo fork "$WINGET_UPSTREAM" --clone=false --default-branch-only
fi
gh repo sync "$WINGET_FORK" --source "$WINGET_UPSTREAM"

pkgs="$workdir/winget-pkgs"
cloned=0
for _ in 1 2 3 4 5 6; do
	if gh repo clone "$WINGET_FORK" "$pkgs" -- --depth 1 --filter=blob:none --sparse --quiet; then
		cloned=1
		break
	fi
	printf '  fork not ready, retrying in 5s...\n' >&2
	rm -rf "$pkgs"
	sleep 5
done
[ "$cloned" -eq 1 ] || die "could not clone $WINGET_FORK"
git -C "$pkgs" sparse-checkout set "$PACKAGE_PATH"
pr_title="$(package_kind "$pkgs"): ${PACKAGE_ID} version ${bare_version}"
dest="${PACKAGE_PATH}/${bare_version}"
mkdir -p "$pkgs/$dest"
cp "$manifest_dir"/*.yaml "$pkgs/$dest/"
git -C "$pkgs" add "$dest"

push_needed=1
if [ "$pr_version" = "$bare_version" ]; then
	git -C "$pkgs" fetch --quiet --depth 1 origin "$expected_oid"
	new_tree="$(git -C "$pkgs" write-tree)"
	new_manifests="$(git -C "$pkgs" rev-parse --verify "${new_tree}:${dest}")"
	open_manifests="$(git -C "$pkgs" rev-parse --verify --quiet "${expected_oid}:${dest}")" || open_manifests=
	if [ "$new_manifests" = "$open_manifests" ]; then
		printf 'the pull request already holds these manifests; nothing to push\n' >&2
		push_needed=0
	fi
fi

if [ "$push_needed" -eq 1 ]; then
	if git -C "$pkgs" diff --cached --quiet; then
		[ -z "$pr_number" ] ||
			die "$WINGET_UPSTREAM already holds these manifests of $bare_version; close $pr_url"
		printf '%s already holds these manifests of %s %s; no pull request is needed\n' \
			"$WINGET_UPSTREAM" "$PACKAGE_ID" "$bare_version" >&2
		exit 0
	fi
	if [ -z "$pr_number" ]; then
		expected_oid="$(git -C "$pkgs" ls-remote origin "refs/heads/$branch" |
			awk -v ref="refs/heads/$branch" '$2 == ref { print $1 }')"
	fi
	git -C "$pkgs" commit --quiet -m "${PACKAGE_ID} version ${bare_version}"
	git -C "$pkgs" push --quiet --force-with-lease="refs/heads/${branch}:${expected_oid}" \
		origin "HEAD:refs/heads/${branch}" ||
		die "could not push to $WINGET_FORK; when its branch changed meanwhile, check that change, then run this again"
fi

if [ -z "$pr_number" ]; then
	pr_url="$(gh pr create --repo "$WINGET_UPSTREAM" --head "${WINGET_FORK%%/*}:${branch}" \
		--title "$pr_title" --body "$pr_body")"
else
	current="$(jq --arg title "$pr_title" --arg body "$pr_body" \
		'.[0] | .title == $title and (.body // "" | gsub("\r"; "") | contains($body))' "$workdir/prs.json")"
	if [ "$current" != true ]; then
		gh api --method PATCH "repos/${WINGET_UPSTREAM}/pulls/${pr_number}" \
			-f title="$pr_title" -f body="$pr_body" --silent
	fi
	pr_state="$(gh api "repos/${WINGET_UPSTREAM}/pulls/${pr_number}" --jq .state)"
	[ "$pr_state" = open ] || die "$pr_url is no longer open; run this again to open a new pull request"
fi

step "done"
cat >&2 <<EOF
release:   https://github.com/${REPO_SLUG}/releases/tag/${version}
manifests: ${dest}
pull:      ${pr_url}
verify:    winget install ${PACKAGE_ID}
EOF
