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
STABLE_VERSION_RE='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
BETA_VERSION_RE='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-(alpha|beta|rc)\.(0|[1-9][0-9]*))?$'
STABLE_VERSION_JQ='\A(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)\z'
BETA_VERSION_JQ='\A(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)(-(alpha|beta|rc)[.](0|[1-9][0-9]*))?\z'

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
  --dry-run        print each target package's path, action, and manifests on
                   stdout; do not fork, push, or open or update a PR
  --checksums F    read checksums from local file F instead of the release
  --release-date D YYYY-MM-DD for ReleaseDate (default: the GitHub Release day)
  --existing-tree DIR
                   with --dry-run: also check a winget-pkgs checkout at DIR and
                   print pr_kind or skip_reason for each target package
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

is_valid_package_version() {
	local allows_pre="$1" v="$2"
	if [ "$allows_pre" -eq 1 ]; then
		[[ "$v" =~ $BETA_VERSION_RE ]]
	else
		[[ "$v" =~ $STABLE_VERSION_RE ]]
	fi
}

cmp_uint() {
	local LC_ALL=C a="$1" b="$2"
	if [ "${#a}" -lt "${#b}" ]; then
		printf '%s' -1
		return
	fi
	if [ "${#a}" -gt "${#b}" ]; then
		printf '%s' 1
		return
	fi
	if [ "$a" = "$b" ]; then
		printf '%s' 0
		return
	fi
	if [[ "$a" < "$b" ]]; then
		printf '%s' -1
	else
		printf '%s' 1
	fi
}

stage_rank() {
	case "$1" in
	alpha) printf '%s' 1 ;;
	beta) printf '%s' 2 ;;
	rc) printf '%s' 3 ;;
	"") printf '%s' 4 ;;
	*) die "unknown prerelease stage: $1" ;;
	esac
}

semver_cmp() {
	local a="$1" b="$2"
	local a1 a2 a3 a_stage a_pre a_rank
	local b1 b2 b3 b_stage b_pre b_rank
	local c
	[[ "$a" =~ $BETA_VERSION_RE ]] || die "invalid version for comparison: $a"
	a1="${BASH_REMATCH[1]}"
	a2="${BASH_REMATCH[2]}"
	a3="${BASH_REMATCH[3]}"
	a_stage="${BASH_REMATCH[5]-}"
	a_pre="${BASH_REMATCH[6]-0}"
	[ -n "$a_pre" ] || a_pre=0
	a_rank="$(stage_rank "$a_stage")"

	[[ "$b" =~ $BETA_VERSION_RE ]] || die "invalid version for comparison: $b"
	b1="${BASH_REMATCH[1]}"
	b2="${BASH_REMATCH[2]}"
	b3="${BASH_REMATCH[3]}"
	b_stage="${BASH_REMATCH[5]-}"
	b_pre="${BASH_REMATCH[6]-0}"
	[ -n "$b_pre" ] || b_pre=0
	b_rank="$(stage_rank "$b_stage")"

	for pair in "$a1:$b1" "$a2:$b2" "$a3:$b3" "$a_rank:$b_rank" "$a_pre:$b_pre"; do
		c="$(cmp_uint "${pair%%:*}" "${pair#*:}")"
		if [ "$c" -ne 0 ]; then
			printf '%s' "$c"
			return
		fi
	done
	printf '%s' 0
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
	is_prerelease=1
else
	is_prerelease=0
fi

channel_count=0
ch_id=()
ch_path=()
ch_name=()
ch_moniker=()
ch_allows_pre=()
ch_pattern=()
ch_status=()
ch_reason=()
ch_pr_num=()
ch_pr_url=()
ch_branch=()
ch_oid=()
ch_pr_ver=()
ch_pr_kind=()
ch_upstream_max=()
ch_prs_file=()
ch_manifest_dir=()

add_channel() {
	local i="$channel_count"
	ch_id[i]="$1"
	ch_path[i]="$2"
	ch_name[i]="$3"
	ch_moniker[i]="$4"
	ch_allows_pre[i]="$5"
	ch_pattern[i]="$6"
	ch_status[i]="pending"
	ch_reason[i]=""
	ch_pr_num[i]=""
	ch_pr_url[i]=""
	ch_branch[i]=""
	ch_oid[i]=""
	ch_pr_ver[i]=""
	ch_pr_kind[i]=""
	ch_upstream_max[i]=""
	ch_prs_file[i]=""
	ch_manifest_dir[i]=""
	channel_count=$((channel_count + 1))
}

if [ "$is_prerelease" -eq 0 ]; then
	add_channel "$STABLE_PACKAGE_ID" "$STABLE_PACKAGE_PATH" "Kander" "kander" 0 "$STABLE_VERSION_JQ"
fi
add_channel "$BETA_PACKAGE_ID" "$BETA_PACKAGE_PATH" "Kander Beta" "kander-beta" 1 "$BETA_VERSION_JQ"

inspect_tree_channel() {
	local tree="$1" label="$2" i="$3"
	local pkg_id="${ch_id[i]}" pkg_path="${ch_path[i]}" allows_pre="${ch_allows_pre[i]}"
	local dir="${tree}/${pkg_path}" entry name has_versions=0 max_ver=
	if [ -d "$dir" ]; then
		for entry in "$dir"/*/; do
			[ -d "$entry" ] || continue
			name="$(basename "$entry")"
			if [ "$pkg_id" = "$STABLE_PACKAGE_ID" ] && [ "$name" = Beta ]; then
				continue
			fi
			if ! is_valid_package_version "$allows_pre" "$name"; then
				die "[${pkg_id}] unexpected version directory in ${label}: ${pkg_path}/${name}"
			fi
			has_versions=1
			if [ -z "$max_ver" ] || [ "$(semver_cmp "$name" "$max_ver")" -eq 1 ]; then
				max_ver="$name"
			fi
		done
	fi
	if [ "$has_versions" -eq 1 ]; then
		ch_pr_kind[i]="New version"
	else
		ch_pr_kind[i]="New package"
	fi
	ch_upstream_max[i]="$max_ver"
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
if [ "$is_prerelease" -eq 1 ]; then
	release_notes_line="ReleaseNotes: Prerelease build of Kander 2.x. Stable releases are published as ${STABLE_PACKAGE_ID}.
"
fi

write_channel_manifests() {
	local i="$1"
	local pkg_id="${ch_id[i]}" pkg_name="${ch_name[i]}" moniker="${ch_moniker[i]}"
	local manifest_dir="$workdir/manifests/${pkg_id}"
	ch_manifest_dir[i]="$manifest_dir"
	mkdir -p "$manifest_dir"

	cat >"$manifest_dir/${pkg_id}.yaml" <<EOF
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.version.${MANIFEST_VERSION}.schema.json
PackageIdentifier: ${pkg_id}
PackageVersion: ${bare_version}
DefaultLocale: en-US
ManifestType: version
ManifestVersion: ${MANIFEST_VERSION}
EOF

	cat >"$manifest_dir/${pkg_id}.installer.yaml" <<EOF
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.installer.${MANIFEST_VERSION}.schema.json
PackageIdentifier: ${pkg_id}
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

	cat >"$manifest_dir/${pkg_id}.locale.en-US.yaml" <<EOF
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.defaultLocale.${MANIFEST_VERSION}.schema.json
PackageIdentifier: ${pkg_id}
PackageVersion: ${bare_version}
PackageLocale: en-US
Publisher: dualface
PublisherUrl: https://github.com/dualface
PublisherSupportUrl: https://github.com/dualface/kander/issues
Author: dualface
PackageName: ${pkg_name}
PackageUrl: https://github.com/dualface/kander
License: MIT
LicenseUrl: https://github.com/dualface/kander/blob/main/LICENSE
Copyright: Copyright (c) 2026 dualface
ShortDescription: Kanban orchestration for multiple AI coding agents
Description: Kander runs rule-driven parallel development across multiple AI coding agents, with built-in independent review and delivery gates.
Moniker: ${moniker}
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
}

for ((i = 0; i < channel_count; i++)); do
	write_channel_manifests "$i"
done

if [ "$dry_run" -eq 1 ]; then
	if [ -n "$existing_tree" ]; then
		[ -d "$existing_tree" ] || die "no such directory: $existing_tree"
		for ((i = 0; i < channel_count; i++)); do
			inspect_tree_channel "$existing_tree" "$existing_tree" "$i"
		done
	fi
	step "manifests that would be submitted to $WINGET_UPSTREAM"
	for ((i = 0; i < channel_count; i++)); do
		if [ "$i" -gt 0 ]; then
			printf '\n'
		fi
		dest="${ch_path[i]}/${bare_version}"
		printf 'package: %s\n' "${ch_id[i]}"
		printf 'path: %s\n' "$dest"
		action=submit
		skip_reason=
		if [ -n "$existing_tree" ]; then
			printf 'pr_kind: %s\n' "${ch_pr_kind[i]}"
			if [ -n "${ch_upstream_max[i]}" ] && [ "$(semver_cmp "${ch_upstream_max[i]}" "$bare_version")" -eq 1 ]; then
				action=skip
				skip_reason="${existing_tree} already has newer version ${ch_upstream_max[i]} than ${bare_version}"
			elif [ -d "${existing_tree}/${dest}" ] && git diff --no-index --quiet -- "${ch_manifest_dir[i]}" "${existing_tree}/${dest}" >/dev/null 2>&1; then
				action=skip
				skip_reason="${existing_tree} already holds these manifests of ${ch_id[i]} ${bare_version}"
			fi
		fi
		printf 'action: %s\n' "$action"
		if [ "$action" = skip ]; then
			printf 'skip_reason: %s\n' "$skip_reason"
		else
			for file in "${ch_manifest_dir[i]}"/*.yaml; do
				printf '\n----- %s -----\n' "$(basename "$file")"
				cat "$file"
			done
		fi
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

step "looking for open pull requests"
gh api graphql -f query="{user(login:\"${WINGET_FORK%%/*}\"){pullRequests(states:OPEN,first:100,orderBy:{field:CREATED_AT,direction:DESC}){nodes{number url title body headRefName headRefOid headRepository{nameWithOwner} baseRepository{nameWithOwner} files(first:${MAX_PR_FILES}){totalCount nodes{path}}}}}}" \
	>"$workdir/query.json" || die "could not query the open pull requests of ${WINGET_FORK%%/*}"

active_count=0
sparse_paths=()
for ((i = 0; i < channel_count; i++)); do
	pkg_id="${ch_id[i]}"
	pkg_path="${ch_path[i]}"
	prs_file="$workdir/prs_${i}.json"
	ch_prs_file[i]="$prs_file"
	jq -e --arg upstream "$WINGET_UPSTREAM" --arg fork "$WINGET_FORK" --arg prefix "${pkg_id}-" '
		.data.user.pullRequests.nodes | map(select(
			.baseRepository.nameWithOwner == $upstream
			and .headRepository.nameWithOwner == $fork
			and (.headRefName | startswith($prefix) and (ltrimstr($prefix) | test("\\A[0-9]")))
		))' "$workdir/query.json" >"$prs_file" || die "[${pkg_id}] could not read the open pull requests of ${WINGET_FORK%%/*}"

	case "$(jq length "$prs_file")" in
	0)
		ch_branch[i]="${pkg_id}-${bare_version}"
		active_count=$((active_count + 1))
		sparse_paths+=("$pkg_path")
		;;
	1)
		pr_number="$(jq -r '.[0].number' "$prs_file")"
		pr_url="$(jq -r '.[0].url' "$prs_file")"
		branch="$(jq -r '.[0].headRefName' "$prs_file")"
		expected_oid="$(jq -r '.[0].headRefOid' "$prs_file")"
		pr_version="$(jq -r --arg dir "${pkg_path}/" --arg pattern "${ch_pattern[i]}" '
			.[0].files
			| if .totalCount == (.nodes | length) then [.nodes[].path] else [] end
			| map(if startswith($dir) then ltrimstr($dir) | split("/") else [] end)
			| map(if length == 2 and (.[1] | length > 0 and . != "." and . != "..") then .[0] else "" end)
			| unique
			| if length == 1 and (.[0] | test($pattern)) then .[0] else "" end
		' "$prs_file")"
		[ -n "$pr_version" ] ||
			die "[${pkg_id}] ${pr_url} does not change exactly one version directory of ${pkg_id} with at most ${MAX_PR_FILES} files; fix or close it, then run this again"
		ch_pr_num[i]="$pr_number"
		ch_pr_url[i]="$pr_url"
		ch_branch[i]="$branch"
		ch_oid[i]="$expected_oid"
		ch_pr_ver[i]="$pr_version"
		if [ "$(semver_cmp "$pr_version" "$bare_version")" -eq 1 ]; then
			ch_status[i]="skipped"
			ch_reason[i]="${pr_url} already submits ${pr_version}, which is newer than ${bare_version}"
			printf 'skipping %s: %s\n' "$pkg_id" "${ch_reason[i]}" >&2
		else
			active_count=$((active_count + 1))
			sparse_paths+=("$pkg_path")
		fi
		;;
	*)
		jq -r '.[].url' "$prs_file" >&2
		die "[${pkg_id}] more than one open pull request for ${pkg_id}; close all but one, then run this again"
		;;
	esac
done

if [ "$active_count" -gt 0 ]; then
	step "preparing $WINGET_FORK"
	if ! gh repo view "$WINGET_FORK" >/dev/null 2>&1; then
		gh repo fork "$WINGET_UPSTREAM" --clone=false --default-branch-only || die "could not fork $WINGET_UPSTREAM"
	fi
	gh repo sync "$WINGET_FORK" --source "$WINGET_UPSTREAM" || die "could not sync $WINGET_FORK with $WINGET_UPSTREAM"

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
	git -C "$pkgs" sparse-checkout set "${sparse_paths[@]}" || die "could not configure sparse checkout for $WINGET_FORK"
	upstream_head="$(git -C "$pkgs" rev-parse HEAD)" || die "could not read upstream HEAD"

	for ((i = 0; i < channel_count; i++)); do
		[ "${ch_status[i]}" = pending ] || continue
		inspect_tree_channel "$pkgs" "$WINGET_UPSTREAM" "$i"
		if [ -n "${ch_upstream_max[i]}" ] && [ "$(semver_cmp "${ch_upstream_max[i]}" "$bare_version")" -eq 1 ]; then
			ch_status[i]="skipped"
			ch_reason[i]="${WINGET_UPSTREAM} already has newer version ${ch_upstream_max[i]} than ${bare_version}"
			printf 'skipping %s: %s\n' "${ch_id[i]}" "${ch_reason[i]}" >&2
		fi
	done

	for ((i = 0; i < channel_count; i++)); do
		[ "${ch_status[i]}" = pending ] || continue
		pkg_id="${ch_id[i]}"
		pkg_path="${ch_path[i]}"
		dest="${pkg_path}/${bare_version}"
		pr_number="${ch_pr_num[i]}"
		pr_url="${ch_pr_url[i]}"
		branch="${ch_branch[i]}"
		expected_oid="${ch_oid[i]}"
		pr_version="${ch_pr_ver[i]}"
		pr_title="${ch_pr_kind[i]}: ${pkg_id} version ${bare_version}"
		prs_file="${ch_prs_file[i]}"

		step "syncing ${pkg_id} (${bare_version})"
		if [ -n "$pr_number" ]; then
			printf 'updating %s for %s (version %s)\n' "$pr_url" "$pkg_id" "$pr_version" >&2
		fi
		git -C "$pkgs" checkout --quiet --detach "$upstream_head" || die "[${pkg_id}] could not reset working tree"
		git -C "$pkgs" reset --hard --quiet "$upstream_head" || die "[${pkg_id}] could not reset index"
		git -C "$pkgs" clean -fdq || die "[${pkg_id}] could not clean working tree"
		mkdir -p "$pkgs/$dest"
		cp "${ch_manifest_dir[i]}"/*.yaml "$pkgs/$dest/"
		git -C "$pkgs" add "$dest" || die "[${pkg_id}] could not stage manifests for ${pkg_id}"

		if git -C "$pkgs" diff --cached --quiet; then
			[ -z "$pr_number" ] ||
				die "[${pkg_id}] ${WINGET_UPSTREAM} already holds these manifests of ${pkg_id} ${bare_version}; close ${pr_url}"
			ch_status[i]="skipped"
			ch_reason[i]="${WINGET_UPSTREAM} already holds these manifests of ${pkg_id} ${bare_version}; no pull request is needed"
			printf '%s\n' "${ch_reason[i]}" >&2
			continue
		fi

		push_needed=1
		if [ "$pr_version" = "$bare_version" ]; then
			git -C "$pkgs" fetch --quiet --depth 1 origin "$expected_oid" ||
				die "[${pkg_id}] could not fetch ${expected_oid} from ${WINGET_FORK}"
			new_tree="$(git -C "$pkgs" write-tree)" || die "[${pkg_id}] could not build git tree"
			new_manifests="$(git -C "$pkgs" rev-parse --verify "${new_tree}:${dest}")" ||
				die "[${pkg_id}] could not resolve staged manifests"
			open_manifests="$(git -C "$pkgs" rev-parse --verify --quiet "${expected_oid}:${dest}")" || open_manifests=
			if [ "$new_manifests" = "$open_manifests" ]; then
				printf '[%s] the pull request already holds these manifests; nothing to push\n' "$pkg_id" >&2
				push_needed=0
			fi
		fi

		if [ "$push_needed" -eq 1 ]; then
			if [ -z "$pr_number" ]; then
				expected_oid="$(git -C "$pkgs" ls-remote origin "refs/heads/$branch" |
					awk -v ref="refs/heads/$branch" '$2 == ref { print $1 }')" ||
					die "[${pkg_id}] could not inspect ${WINGET_FORK} branch ${branch}"
			fi
			git -C "$pkgs" commit --quiet -m "${pkg_id} version ${bare_version}" ||
				die "[${pkg_id}] could not commit manifests for ${pkg_id}"
			git -C "$pkgs" push --quiet --force-with-lease="refs/heads/${branch}:${expected_oid}" \
				origin "HEAD:refs/heads/${branch}" ||
				die "[${pkg_id}] could not push to ${WINGET_FORK}; when its branch changed meanwhile, check that change, then run this again"
		fi

		if [ -z "$pr_number" ]; then
			pr_url="$(gh pr create --repo "$WINGET_UPSTREAM" --head "${WINGET_FORK%%/*}:${branch}" \
				--title "$pr_title" --body "$pr_body")" || die "[${pkg_id}] could not create pull request for ${pkg_id}"
			ch_pr_url[i]="$pr_url"
		else
			current="$(jq --arg title "$pr_title" --arg body "$pr_body" \
				'.[0] | .title == $title and (.body // "" | gsub("\r"; "") | contains($body))' "$prs_file")" ||
				die "[${pkg_id}] could not inspect metadata for ${pr_url}"
			if [ "$current" != true ]; then
				gh api --method PATCH "repos/${WINGET_UPSTREAM}/pulls/${pr_number}" \
					-f title="$pr_title" -f body="$pr_body" --silent ||
					die "[${pkg_id}] could not update ${pr_url}"
			fi
			pr_state="$(gh api "repos/${WINGET_UPSTREAM}/pulls/${pr_number}" --jq .state)" ||
				die "[${pkg_id}] could not read state of ${pr_url}"
			[ "$pr_state" = open ] ||
				die "[${pkg_id}] ${pr_url} is no longer open; run this again to open a new pull request"
		fi
		ch_status[i]="submitted"
		printf '[%s] pull: %s\n' "$pkg_id" "${ch_pr_url[i]}" >&2
	done
fi

step "done"
printf 'release:   https://github.com/%s/releases/tag/%s\n' "$REPO_SLUG" "$version" >&2
for ((i = 0; i < channel_count; i++)); do
	printf '\n' >&2
	printf 'package:   %s\n' "${ch_id[i]}" >&2
	printf 'manifests: %s/%s\n' "${ch_path[i]}" "$bare_version" >&2
	if [ "${ch_status[i]}" = skipped ]; then
		printf 'status:    skipped (%s)\n' "${ch_reason[i]}" >&2
	else
		printf 'pull:      %s\n' "${ch_pr_url[i]}" >&2
		printf 'verify:    winget install %s\n' "${ch_id[i]}" >&2
	fi
done
