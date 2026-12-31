#!/usr/bin/env bash

set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
script_repo_root="$(cd "$script_dir/.." && pwd)"
# shellcheck source=scripts/release-build.sh
. "$script_dir/release-build.sh"

dry_run=0
skip_tests=0
assume_yes=0
notes_file=
notes_arg=
output_file=
tag=

usage() {
	cat >&2 <<EOF
usage: scripts/release-rules.sh <tag> --notes FILE [options]

  <tag>          released Kander tag (e.g. v2.1.0 or v2.1.0-beta.1)

Builds, verifies, and publishes a rules package archive as an attachment on an
existing GitHub Release, then pushes an annotated tag rules-<tag>-r<revision>.

options:
  --notes FILE   changelog Markdown file (required, non-empty)
  --dry-run      build and verify without uploading or creating/pushing any tag
  --skip-tests   skip go vet and go test (only valid with --dry-run)
  --yes          skip interactive confirmation before upload
  --output FILE  with --dry-run: copy the built rules package archive to FILE
  -h, --help     show this message
EOF
	exit 2
}

step() {
	printf '\n==> %s\n' "$*" >&2
}

while [ $# -gt 0 ]; do
	case "$1" in
	--notes)
		shift
		[ $# -gt 0 ] || die "--notes requires a file path"
		notes_file="$1"
		notes_arg="$1"
		;;
	--notes=*)
		notes_file="${1#--notes=}"
		notes_arg="$notes_file"
		;;
	--dry-run) dry_run=1 ;;
	--skip-tests) skip_tests=1 ;;
	--yes) assume_yes=1 ;;
	--output)
		shift
		[ $# -gt 0 ] || die "--output requires a file path"
		output_file="$1"
		;;
	--output=*)
		output_file="${1#--output=}"
		;;
	-h | --help) usage ;;
	-*) die "unknown option: $1" ;;
	*)
		[ -n "$tag" ] && die "unexpected extra argument: $1"
		tag="$1"
		;;
	esac
	shift
done

[ -n "$tag" ] || usage
[ -n "$notes_file" ] || die "--notes is required"
if [ "$skip_tests" -eq 1 ] && [ "$dry_run" -ne 1 ]; then
	die "--skip-tests can only be used with --dry-run"
fi
if [ -n "$output_file" ] && [ "$dry_run" -ne 1 ]; then
	die "--output can only be used with --dry-run"
fi

caller_pwd="$PWD"
if [[ "$notes_file" != /* ]]; then
	notes_file="$caller_pwd/$notes_file"
fi
if [ -n "$output_file" ] && [[ "$output_file" != /* ]]; then
	output_file="$caller_pwd/$output_file"
fi

[ -f "$notes_file" ] && [ -r "$notes_file" ] || die "notes file not found or not readable: $notes_file"
if ! grep -q '[^[:space:]]' "$notes_file"; then
	die "notes file is empty: $notes_file"
fi

for tool in git go gh; do
	command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done
gh auth status >/dev/null 2>&1 || die "gh is not authenticated; run: gh auth login"

repo_root="$(git rev-parse --show-toplevel 2>/dev/null)" || die "not inside a git repository"
cd "$repo_root"

workdir="$(mktemp -d)"
worktree=

cleanup() {
	local code=$?
	if [ -n "$worktree" ] && [ -e "$worktree" ]; then
		git -C "$repo_root" worktree remove --force "$worktree" >/dev/null 2>&1 || true
	fi
	if [ -n "$workdir" ] && [ -d "$workdir" ]; then
		rm -rf "$workdir"
	fi
	if [ -n "$worktree" ]; then
		git -C "$repo_root" worktree prune >/dev/null 2>&1 || true
	fi
	return "$code"
}
trap cleanup EXIT

rulespack_bin="${KANDER_RULESPACK_BIN-}"
if [ -z "$rulespack_bin" ] || [ ! -x "$rulespack_bin" ]; then
	rulespack_bin="$workdir/rulespack"
	(cd "$script_repo_root" && go build -o "$rulespack_bin" ./scripts/rulespack) ||
		die "failed to build scripts/rulespack helper"
fi

rules_version="$("$rulespack_bin" validate-tag -tag "$tag")" || exit 1

if [ "$dry_run" -eq 1 ]; then
	printf 'dry run: no tag will be created and nothing will be uploaded\n' >&2
fi

step "fetching origin/main and tags"
git fetch --quiet origin +refs/heads/main:refs/remotes/origin/main --tags ||
	die "failed to fetch origin/main and tags"

base_commit="$(git rev-parse -q --verify "refs/tags/${tag}^{commit}" 2>/dev/null)" ||
	die "tag $tag does not exist"
git rev-parse -q --verify "refs/remotes/origin/main^{commit}" >/dev/null 2>&1 ||
	die "origin/main does not exist"

tag_has_rulespack=0
if [ "$(git cat-file -t "${base_commit}:internal/rulespack" 2>/dev/null || true)" = tree ]; then
	tag_has_rulespack=1
fi
if [ "$tag_has_rulespack" -eq 0 ]; then
	if [ "$dry_run" -eq 0 ]; then
		die "tag $tag does not support online rules updates (missing internal/rulespack)"
	fi
	printf 'warning: tag %s does not contain internal/rulespack; real publishing would be rejected\n' "$tag" >&2
fi

step "inspecting GitHub Release $tag"
if ! gh release view "$tag" --repo "$REPO_SLUG" --json isDraft,assets >"$workdir/release.json" 2>/dev/null; then
	die "release $tag does not exist on $REPO_SLUG or could not be queried"
fi

git ls-remote --tags origin "refs/tags/rules-${tag}-r*" >"$workdir/remote-tags.txt" ||
	die "failed to list remote rules tags from origin"
git tag --list "rules-${tag}-r*" >"$workdir/local-tags.txt" ||
	die "failed to list local rules tags"

inspect_out="$("$rulespack_bin" inspect-release \
	-tag "$tag" \
	-release-json "$workdir/release.json" \
	-remote-tags "$workdir/remote-tags.txt" \
	-local-tags "$workdir/local-tags.txt")" || exit 1

mode=
next_revision=
recover_revision=
recover_asset=
recover_sha256=
while IFS='=' read -r key val; do
	case "$key" in
	mode) mode="$val" ;;
	next_revision) next_revision="$val" ;;
	recover_revision) recover_revision="$val" ;;
	recover_asset) recover_asset="$val" ;;
	recover_sha256) recover_sha256="$val" ;;
	esac
done <<<"$inspect_out"

apply_rules_commits() {
	local wt="$1" commits_file="$2" sha subject patch_file err_file conflicts
	patch_file="$workdir/commit.patch"
	err_file="$workdir/apply.err"
	while IFS= read -r sha; do
		[ -n "$sha" ] || continue
		subject="$(git -C "$repo_root" show -s --format='%s' "$sha" 2>/dev/null || true)"
		if ! git -C "$repo_root" rev-parse -q --verify "${sha}^{commit}" >/dev/null 2>&1; then
			die "source commit $sha does not exist in this repository"
		fi
		git -C "$repo_root" diff-tree --no-commit-id -p --binary --root --no-renames "$sha" -- rules/ >"$patch_file"
		if [ ! -s "$patch_file" ]; then
			continue
		fi
		if ! git -C "$wt" apply --index "$patch_file" 2>"$err_file"; then
			printf 'error: commit %s (%s) could not be applied cleanly to rules/\n' "$sha" "$subject" >&2
			conflicts="$(awk '
				/^error: patch failed: / {
					sub(/^error: patch failed: /, "")
					sub(/:[0-9]+$/, "")
					if (!seen[$0]++) print $0
					next
				}
				/^error: [^:]+: / {
					sub(/^error: /, "")
					sub(/: .*$/, "")
					if (!seen[$0]++) print $0
				}
			' "$err_file")"
			if [ -n "$conflicts" ]; then
				printf 'conflicting files:\n' >&2
				while IFS= read -r cf; do
					[ -n "$cf" ] || continue
					printf '  %s\n' "$cf" >&2
				done <<<"$conflicts"
			fi
			cat "$err_file" >&2
			exit 1
		fi
		if ! git -C "$wt" diff --cached --quiet; then
			git -C "$wt" commit -q --no-verify -m "Apply rules from $sha" ||
				die "failed to commit rules from $sha in temporary worktree"
		fi
	done <"$commits_file"
}

run_worktree_tests() {
	local wt="$1"
	if [ "$dry_run" -eq 1 ] && [ "$skip_tests" -eq 1 ]; then
		printf 'skipping go vet and go test (--dry-run --skip-tests)\n' >&2
		return 0
	fi
	step "running go vet ./... on $tag with applied rules"
	(cd "$wt" && go vet ./...) || die "go vet ./... failed on $tag with applied rules"
	step "running go test -timeout 30m ./... on $tag with applied rules"
	(cd "$wt" && go test -timeout 30m ./...) || die "go test -timeout 30m ./... failed on $tag with applied rules"
}

write_tag_message() {
	local rev="$1" asset_name="$2" pkg_sha="$3" commits_file="$4" out_file="$5" sha has_any=0
	{
		printf 'kander rules %s-r%s\n\n' "$rules_version" "$rev"
		printf 'rules_version: %s\n' "$rules_version"
		printf 'revision: %s\n' "$rev"
		printf 'base_commit: %s\n' "$base_commit"
		printf 'package: %s\n' "$asset_name"
		printf 'package_sha256: %s\n' "$pkg_sha"
		while IFS= read -r sha; do
			[ -n "$sha" ] || continue
			if [ "$has_any" -eq 0 ]; then
				printf 'source_commits:\n'
				has_any=1
			fi
			printf -- '- %s\n' "$sha"
		done <"$commits_file"
		if [ "$has_any" -eq 0 ]; then
			printf 'source_commits: none\n'
		fi
	} >"$out_file"
}

print_commit_list() {
	local heading="$1" file="$2" sha subject count=0
	printf '%s:\n' "$heading" >&2
	while IFS= read -r sha; do
		[ -n "$sha" ] || continue
		subject="$(git -C "$repo_root" show -s --format='%s' "$sha" 2>/dev/null || true)"
		printf '  %s %s\n' "${sha:0:8}" "$subject" >&2
		count=$((count + 1))
	done <"$file"
	if [ "$count" -eq 0 ]; then
		printf '  (none)\n' >&2
	fi
}

if [ "$mode" = recover ]; then
	rule_tag="rules-${tag}-r${recover_revision}"
	step "recovering interrupted publish: asset $recover_asset exists without remote tag $rule_tag"

	mkdir -p "$workdir/recover"
	if ! gh release download "$tag" --repo "$REPO_SLUG" --pattern "$recover_asset" --dir "$workdir/recover"; then
		die "failed to download $recover_asset from release $tag during recovery; tag $rule_tag was not pushed. Rerun: scripts/release-rules.sh $tag --notes $notes_arg"
	fi
	[ -f "$workdir/recover/$recover_asset" ] ||
		die "downloaded asset $recover_asset is missing after download; tag $rule_tag was not pushed. Rerun: scripts/release-rules.sh $tag --notes $notes_arg"

	"$rulespack_bin" verify \
		-archive "$workdir/recover/$recover_asset" \
		-sha256 "$recover_sha256" \
		-rules-version "$rules_version" \
		-revision "$recover_revision" \
		-base-commit "$base_commit" \
		-print-source-commits >"$workdir/recover-commits.txt" ||
		die "uploaded asset $recover_asset failed verification against release digest or base commit; tag $rule_tag was not pushed"

	worktree="$workdir/wt"
	git worktree add --quiet --detach "$worktree" "$base_commit" ||
		die "failed to create temporary worktree at $base_commit"
	(cd "$worktree" && go list -json ./rules) >"$workdir/base-embed.json" ||
		die "failed to inspect embedded rules at $tag"

	apply_rules_commits "$worktree" "$workdir/recover-commits.txt"
	"$rulespack_bin" check-diff -worktree "$worktree" -base "$base_commit" -base-embed "$workdir/base-embed.json" || exit 1
	"$rulespack_bin" verify \
		-archive "$workdir/recover/$recover_asset" \
		-sha256 "$recover_sha256" \
		-rules-version "$rules_version" \
		-revision "$recover_revision" \
		-base-commit "$base_commit" \
		-compare-worktree "$worktree" \
		-compare-base-embed "$workdir/base-embed.json" ||
		die "rebuilt rules content does not match uploaded asset $recover_asset; tag $rule_tag was not pushed"

	run_worktree_tests "$worktree"

	if [ "$dry_run" -eq 1 ]; then
		printf '\nrecovery dry run verified %s (sha256: %s); would push tag %s without creating a new revision\n' \
			"$recover_asset" "$recover_sha256" "$rule_tag" >&2
		exit 0
	fi

	wt_head="$(git -C "$worktree" rev-parse HEAD)"
	write_tag_message "$recover_revision" "$recover_asset" "$recover_sha256" "$workdir/recover-commits.txt" "$workdir/tag-msg.txt"
	git tag -f -a "$rule_tag" -F "$workdir/tag-msg.txt" "$wt_head" ||
		die "failed to create tag $rule_tag"
	step "pushing tag $rule_tag"
	if ! git push origin "refs/tags/$rule_tag"; then
		git tag -d "$rule_tag" >/dev/null 2>&1 || true
		die "asset $recover_asset is verified on release $tag, but pushing tag $rule_tag failed. Rerun: scripts/release-rules.sh $tag --notes $notes_arg"
	fi
	printf '\nrecovered and pushed tag %s for %s (sha256: %s)\n' "$rule_tag" "$recover_asset" "$recover_sha256" >&2
	exit 0
fi

step "selecting pure-rules commits in $tag..origin/main"
"$rulespack_bin" select-commits \
	-repo "$repo_root" \
	-base "$base_commit" \
	-head "origin/main" \
	-selected-out "$workdir/selected.txt" \
	-skipped-out "$workdir/skipped.txt" >/dev/null

step "applying selected commits onto temporary worktree at $tag"
worktree="$workdir/wt"
git worktree add --quiet --detach "$worktree" "$base_commit" ||
	die "failed to create temporary worktree at $base_commit"
(cd "$worktree" && go list -json ./rules) >"$workdir/base-embed.json" ||
	die "failed to inspect embedded rules at $tag"

apply_rules_commits "$worktree" "$workdir/selected.txt"

step "verifying diff against $tag"
"$rulespack_bin" check-diff -worktree "$worktree" -base "$base_commit" -base-embed "$workdir/base-embed.json" >/dev/null || exit 1

run_worktree_tests "$worktree"

step "building rules package (revision $next_revision)"
build_kv="$("$rulespack_bin" build \
	-worktree "$worktree" \
	-base-embed "$workdir/base-embed.json" \
	-rules-version "$rules_version" \
	-revision "$next_revision" \
	-min-kander-version "$rules_version" \
	-base-commit "$base_commit" \
	-source-commits "$workdir/selected.txt" \
	-notes "$notes_file" \
	-out-dir "$workdir/out" \
	-format kv)" || exit 1

asset_name=
pkg_path=
pkg_sha256=
file_count=
while IFS='=' read -r key val; do
	case "$key" in
	asset_name) asset_name="$val" ;;
	path) pkg_path="$val" ;;
	sha256) pkg_sha256="$val" ;;
	file_count) file_count="$val" ;;
	esac
done <<<"$build_kv"

"$rulespack_bin" verify \
	-archive "$pkg_path" \
	-sha256 "$pkg_sha256" \
	-rules-version "$rules_version" \
	-revision "$next_revision" \
	-base-commit "$base_commit" || die "built archive failed self-verification"

rule_tag="rules-${tag}-r${next_revision}"

printf '\nRules package summary:\n' >&2
printf '  package:        %s\n' "$asset_name" >&2
printf '  sha256:         %s\n' "$pkg_sha256" >&2
printf '  release:        %s (%s)\n' "$tag" "${base_commit:0:8}" >&2
printf '  tag:            %s\n' "$rule_tag" >&2
printf '  embedded files: %s\n' "$file_count" >&2
print_commit_list "Selected commits" "$workdir/selected.txt"
print_commit_list "Skipped commits" "$workdir/skipped.txt"
printf 'Changed files:\n' >&2
changed_files="$(git -C "$worktree" diff --name-status --no-renames "$base_commit" HEAD)"
if [ -n "$changed_files" ]; then
	while IFS= read -r line; do
		printf '  %s\n' "$line" >&2
	done <<<"$changed_files"
else
	printf '  (none)\n' >&2
fi

if [ "$dry_run" -eq 1 ]; then
	if [ -n "$output_file" ]; then
		mkdir -p "$(dirname "$output_file")"
		cp "$pkg_path" "$output_file" || die "failed to copy rules package to $output_file"
		printf 'wrote dry-run rules package to %s\n' "$output_file" >&2
	fi
	printf '\ndry run complete: no tag created and nothing uploaded\n' >&2
	exit 0
fi

if [ "$assume_yes" -eq 0 ]; then
	if [ ! -t 0 ]; then
		die "confirmation requires an interactive terminal; pass --yes to upload without prompting"
	fi
	printf '\nUpload %s to release %s and push tag %s? [y/N] ' "$asset_name" "$tag" "$rule_tag" >&2
	IFS= read -r reply || reply=""
	case "$reply" in
	y | Y | yes | YES | Yes) ;;
	*) die "aborted by user; nothing uploaded and no tag created" ;;
	esac
fi

step "uploading $asset_name to release $tag"
if ! gh release upload "$tag" --repo "$REPO_SLUG" "$pkg_path"; then
	die "upload of $asset_name to release $tag failed (package was built locally, no tag was created). Check release assets on $tag and rerun: scripts/release-rules.sh $tag --notes $notes_arg"
fi

step "verifying uploaded asset digest and re-downloaded bytes"
if ! gh release view "$tag" --repo "$REPO_SLUG" --json isDraft,assets >"$workdir/release-after.json" 2>/dev/null; then
	die "asset $asset_name was uploaded to release $tag, but reading release metadata failed; tag $rule_tag was not pushed. Rerun: scripts/release-rules.sh $tag --notes $notes_arg"
fi
api_sha256="$("$rulespack_bin" inspect-release -tag "$tag" -release-json "$workdir/release-after.json" -asset "$asset_name")" ||
	die "asset $asset_name was uploaded to release $tag, but GitHub Release API did not report a valid sha256 digest; tag $rule_tag was not pushed. Rerun: scripts/release-rules.sh $tag --notes $notes_arg"
if [ "$api_sha256" != "$pkg_sha256" ]; then
	die "GitHub Release API digest ($api_sha256) for $asset_name differs from local archive ($pkg_sha256); tag $rule_tag was not pushed"
fi

mkdir -p "$workdir/downloaded"
if ! gh release download "$tag" --repo "$REPO_SLUG" --pattern "$asset_name" --dir "$workdir/downloaded"; then
	die "asset $asset_name was uploaded to release $tag, but re-downloading it failed; tag $rule_tag was not pushed. Rerun: scripts/release-rules.sh $tag --notes $notes_arg"
fi
downloaded_path="$workdir/downloaded/$asset_name"
[ -f "$downloaded_path" ] ||
	die "re-downloaded asset $asset_name is missing; tag $rule_tag was not pushed. Rerun: scripts/release-rules.sh $tag --notes $notes_arg"

downloaded_sha256="$(sha256_of "$downloaded_path")" ||
	die "could not hash re-downloaded $asset_name; tag $rule_tag was not pushed"
if ! cmp -s "$pkg_path" "$downloaded_path" || [ "$downloaded_sha256" != "$pkg_sha256" ] || [ "$downloaded_sha256" != "$api_sha256" ]; then
	die "re-downloaded $asset_name (sha256: $downloaded_sha256) differs from local archive ($pkg_sha256) or API digest ($api_sha256); tag $rule_tag was not pushed"
fi
"$rulespack_bin" verify \
	-archive "$downloaded_path" \
	-sha256 "$api_sha256" \
	-rules-version "$rules_version" \
	-revision "$next_revision" \
	-base-commit "$base_commit" ||
	die "re-downloaded $asset_name failed rules package verification; tag $rule_tag was not pushed"

step "pushing annotated tag $rule_tag"
wt_head="$(git -C "$worktree" rev-parse HEAD)"
write_tag_message "$next_revision" "$asset_name" "$pkg_sha256" "$workdir/selected.txt" "$workdir/tag-msg.txt"
git tag -a "$rule_tag" -F "$workdir/tag-msg.txt" "$wt_head" ||
	die "asset $asset_name was uploaded and verified on release $tag, but creating tag $rule_tag failed"
if ! git push origin "refs/tags/$rule_tag"; then
	git tag -d "$rule_tag" >/dev/null 2>&1 || true
	die "asset $asset_name was uploaded and verified on release $tag, but pushing tag $rule_tag failed. Rerun: scripts/release-rules.sh $tag --notes $notes_arg"
fi

step "done"
printf 'published %s (sha256: %s) to https://github.com/%s/releases/tag/%s and pushed tag %s\n' \
	"$asset_name" "$pkg_sha256" "$REPO_SLUG" "$tag" "$rule_tag" >&2
