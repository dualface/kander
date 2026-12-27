#!/usr/bin/env bash

set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/release-build.sh
. "$script_dir/release-build.sh"

TAP_SLUG=dualface/homebrew-tap
RELEASE_BRANCH=main
PRERELEASE_BRANCH=v2
TAP_TARGETS=(darwin-arm64 darwin-amd64 linux-arm64 linux-amd64)

skip_tag=0
skip_tap=0
skip_tests=0
resume=0
dry_run=0
checksums_file=

usage() {
	cat >&2 <<EOF
usage: scripts/release.sh [options] <version>

  <version>      release tag v2.Y.Z (from main, updates Formula/kander.rb)
                 or v2.Y.Z-alpha|beta|rc.N (from v2, updates Formula/kander-beta.rb)

Pushes the tag, waits for the Release workflow to build it, signs and notarizes the macOS
packages with scripts/sign-macos.sh, publishes the GitHub Release, and updates
the Homebrew formula. KANDER_SIGN_HOST must name the macOS signing host.
KANDER_NOTARY_PROFILE must name its notarytool keychain profile.

options:
  --resume       the tag is already pushed and its release is not published yet:
                 start again from the packages the workflow built; when the
                 release is already published, only check its packages
  --skip-tag     only wait for the published release and update the tap
  --skip-tap     tag and release only, leave the Homebrew formula alone
  --no-test      skip the release gate check before tagging (the check needs a
                 successful release-gate.yml run on the commit to tag)
  --dry-run      touch nothing: no tag, no push; print the formula instead
  --checksums F  read checksums from local file F instead of downloading them
                 (implies --dry-run; for checking the formula template)
  -h, --help     show this message
EOF
	exit 2
}

step() {
	printf '\n==> %s\n' "$*" >&2
}

version=
while [ $# -gt 0 ]; do
	case "$1" in
	--skip-tag) skip_tag=1 ;;
	--skip-tap) skip_tap=1 ;;
	--resume) resume=1 ;;
	--no-test) skip_tests=1 ;;
	--dry-run) dry_run=1 ;;
	--checksums)
		shift
		[ $# -gt 0 ] || die "--checksums needs a file path"
		checksums_file="$1"
		dry_run=1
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
if [ "$resume" -eq 1 ] && [ $((skip_tag + dry_run)) -gt 0 ]; then
	die "--resume cannot be combined with --skip-tag, --dry-run, or --checksums"
fi

if ! [[ "$version" =~ ^v2\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-(alpha|beta|rc)\.(0|[1-9][0-9]*))?$ ]]; then
	die "version must look like v2.0.0 or v2.0.0-beta.1, got: $version"
fi
bare_version="${version#v}"

prerelease=0
formula_name=kander
formula_class=Kander
case "$version" in
*-*)
	prerelease=1
	RELEASE_BRANCH="$PRERELEASE_BRANCH"
	formula_name=kander-beta
	formula_class=KanderBeta
	;;
esac
formula_file="Formula/${formula_name}.rb"

for tool in git awk; do
	command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done
if [ -z "$checksums_file" ]; then
	command -v gh >/dev/null 2>&1 || die "missing required tool: gh"
	gh auth status >/dev/null 2>&1 || die "gh is not authenticated; run: gh auth login"
fi

repo_root="$(git rev-parse --show-toplevel 2>/dev/null)" || die "not inside a git repository"
cd "$repo_root"

workdir=
release_outcome=
cleanup() {
	local code=$?
	if [ -n "$workdir" ] && [ -d "$workdir" ]; then rm -rf "$workdir"; fi
	if [ -n "$release_outcome" ] && [ "$code" -ne 0 ]; then
		if [ "$release_outcome" = unknown ]; then
			printf '\n%s may already be published. Check it with:\n  gh release view %s --repo %s --json isDraft\nThis command only checks a published release and continues an unpublished one:\n' \
				"$version" "$version" "$REPO_SLUG" >&2
		else
			printf '\n%s is tagged but not published. Continue with:\n' "$version" >&2
		fi
		printf '  Set KANDER_NOTARY_PROFILE to the signing host profile before resuming an unpublished release.\n' >&2
		printf '  KANDER_SIGN_HOST=%q scripts/release.sh --resume %s%s\n' \
			"${KANDER_SIGN_HOST:-user@host}" "$([ "$skip_tap" -eq 0 ] || printf -- '--skip-tap ')" "$version" >&2
	fi
}
trap cleanup EXIT

if [ -n "$checksums_file" ] && [ ! -f "$checksums_file" ]; then
	die "no such checksums file: $checksums_file"
fi

if [ "$dry_run" -eq 1 ]; then
	printf 'dry run: no tag will be created and nothing will be pushed\n' >&2
fi

release_state() {
	local rows
	rows="$(gh api --paginate "repos/$REPO_SLUG/releases?per_page=100" \
		--jq ".[] | select(.tag_name == \"$version\") | [.id, .draft] | @tsv")" ||
		die "could not read the releases of $REPO_SLUG"
	printf '%s\n' "$rows" | awk -F '\t' '
		$2 == "false" { published = 1 }
		$2 == "true" { drafts++; id = $1 }
		END {
			if (published) print "published"
			else if (drafts > 1) print "several-drafts"
			else if (drafts == 1) print "draft " id
			else print "none"
		}'
}

check_published() {
	local dir="$workdir/published" patterns=() name
	mkdir "$dir"
	for name in "${PACKAGES[@]}" checksums.txt; do patterns+=(--pattern "$name"); done
	gh release download "$version" --repo "$REPO_SLUG" --dir "$dir" "${patterns[@]}" ||
		die "could not download the packages of the published release $version"
	check_packages "$dir"
}

publish_release() {
	local state packages="$workdir/packages" assets asset name uploaded="$workdir/uploaded" flags sha uploaded_sha edited=1 attempt

	step "downloading the built packages of $version"
	download_build "$version" "$packages"

	step "signing and notarizing the macOS packages"
	"$script_dir/sign-macos.sh" --version "$bare_version" "$packages" || die "the macOS packages are not signed and notarized"
	for name in "${PACKAGES[@]}"; do
		sha="$(sha256_of "$packages/$name")" || die "could not hash $name"
		printf '%s  %s\n' "$sha" "$name" >>"$workdir/checksums.new"
	done
	mv "$workdir/checksums.new" "$packages/checksums.txt"

	step "uploading to the draft release $version"
	state="$(release_state)"
	case "$state" in
	none)
		flags=(--draft --verify-tag --title "kander $bare_version" --generate-notes)
		[ "$prerelease" -eq 0 ] || flags+=(--prerelease)
		gh release create "$version" --repo "$REPO_SLUG" "${flags[@]}" >&2 || die "could not create the draft release $version"
		;;
	draft\ *)
		assets="$(gh api --paginate "repos/$REPO_SLUG/releases/${state#draft }/assets?per_page=100" --jq '.[].id')" ||
			die "could not read the attachments of the draft release $version"
		for asset in $assets; do
			gh api --method DELETE "repos/$REPO_SLUG/releases/assets/$asset" || die "could not delete an attachment of the draft release $version"
		done
		;;
	published)
		release_outcome=
		die "release $version was published in the meantime; check it with --resume"
		;;
	*) die "there is more than one draft release for $version; delete them on https://github.com/$REPO_SLUG/releases" ;;
	esac
	(cd "$packages" && gh release upload "$version" --repo "$REPO_SLUG" "${PACKAGES[@]}" checksums.txt) ||
		die "could not upload the packages of $version"

	step "checking the uploaded packages"
	mkdir "$uploaded"
	gh release download "$version" --repo "$REPO_SLUG" --dir "$uploaded" || die "could not download the uploaded packages of $version"
	for name in "${PACKAGES[@]}" checksums.txt; do
		[ -f "$uploaded/$name" ] || die "$name is missing from the draft release $version"
		uploaded_sha="$(sha256_of "$uploaded/$name")" || die "could not hash $name from the draft release $version"
		sha="$(sha256_of "$packages/$name")" || die "could not hash $name"
		[ "$uploaded_sha" = "$sha" ] || die "$name in the draft release $version differs from the signed package"
	done

	step "publishing $version"
	flags=(--draft=false --verify-tag)
	if [ "$prerelease" -eq 1 ]; then flags+=(--prerelease --latest=false); else flags+=(--prerelease=false --latest); fi
	release_outcome=unknown
	gh release edit "$version" --repo "$REPO_SLUG" "${flags[@]}" >&2 || edited=0
	for attempt in 1 2 3 4 5; do
		state="$(release_state)" || state=unknown
		if [ "$state" = published ] || [ "$attempt" -eq 5 ]; then break; fi
		sleep 3
	done
	case "$state" in
	published) release_outcome= ;;
	draft\ *)
		release_outcome=unpublished
		[ "$edited" -eq 1 ] || die "could not publish $version"
		die "release $version is still a draft"
		;;
	*) die "could not confirm whether $version was published" ;;
	esac
	printf 'published https://github.com/%s/releases/tag/%s\n' "$REPO_SLUG" "$version" >&2
}

if [ "$skip_tag" -eq 0 ] && [ "$resume" -eq 0 ] && [ "$dry_run" -eq 0 ]; then
	step "preflight"

	branch="$(git rev-parse --abbrev-ref HEAD)"
	[ "$branch" = "$RELEASE_BRANCH" ] || die "releases are cut from $RELEASE_BRANCH, current branch is $branch"

	[ -z "$(git status --porcelain)" ] || die "working tree is not clean; commit or stash first"

	git fetch --quiet origin "$RELEASE_BRANCH" --tags
	local_head="$(git rev-parse HEAD)"
	remote_head="$(git rev-parse "origin/$RELEASE_BRANCH")"
	[ "$local_head" = "$remote_head" ] ||
		die "HEAD ($local_head) differs from origin/$RELEASE_BRANCH ($remote_head); push or pull first"

	[ -f CHANGELOG.md ] || die "CHANGELOG.md not found; add a '## $version — YYYY-MM-DD' section first"
	changelog_head="$(grep -m1 '^## ' CHANGELOG.md || true)"
	printf '%s\n' "$changelog_head" | grep -Fq "## $version — " &&
		printf '%s\n' "$changelog_head" | grep -Eq ' — [0-9]{4}-[0-9]{2}-[0-9]{2}$' ||
		if [ "$prerelease" -eq 1 ]; then
			die "the top section of CHANGELOG.md is '${changelog_head:-<none>}'; add '## $version — YYYY-MM-DD' covering every user-visible change since the previous tag, commit it on $RELEASE_BRANCH, and push $RELEASE_BRANCH"
		else
			die "the top section of CHANGELOG.md is '${changelog_head:-<none>}'; add '## $version — YYYY-MM-DD' covering every user-visible change since the previous tag, commit it on develop, and fast-forward $RELEASE_BRANCH"
		fi

	if git rev-parse -q --verify "refs/tags/$version" >/dev/null; then
		die "tag $version already exists locally"
	fi
	if [ -n "$(git ls-remote --tags origin "refs/tags/$version")" ]; then
		die "tag $version already exists on origin"
	fi

	if [ "$skip_tests" -eq 0 ]; then
		step "release gate: a successful release-gate.yml run on $local_head"
		gate_dispatch="gh workflow run release-gate.yml --repo $REPO_SLUG --ref $RELEASE_BRANCH (or: git push origin $local_head:refs/heads/release-gate/$version)"
		gate_runs="$(gh run list --repo "$REPO_SLUG" --workflow release-gate.yml --commit "$local_head" \
			--limit 50 --json databaseId,headSha,status,conclusion \
			--jq '.[] | [.databaseId, .headSha, .status, .conclusion] | @tsv')" ||
			die "could not query the release gate runs of $local_head; no tag was created. Retry, or start the gate with: $gate_dispatch"
		gate_run="$(printf '%s\n' "$gate_runs" | awk -F '\t' -v head="$local_head" \
			'$2 == head && $3 == "completed" && $4 == "success" { print $1; exit }')"
		[ -n "$gate_run" ] ||
			die "no successful release-gate.yml run on $local_head; no tag was created. Start the gate with: $gate_dispatch, wait for it to succeed, then run this script again"
		printf 'release gate passed: https://github.com/%s/actions/runs/%s\n' "$REPO_SLUG" "$gate_run" >&2
	else
		printf 'skipping the release gate check (--no-test)\n' >&2
	fi

	step "checking macOS signing and notarization access"
	"$script_dir/sign-macos.sh" --check || die "the macOS packages cannot be signed and notarized; no tag was created"

	step "tagging $version at $local_head"
	git tag -a "$version" -m "kander $bare_version"
	git push origin "$version"
	release_outcome=unpublished
	printf 'pushed tag %s; the Release workflow should start shortly\n' "$version" >&2
fi

workdir="$(mktemp -d)"

if [ "$resume" -eq 1 ]; then
	step "reading the state of release $version"
	state="$(release_state)"
	if [ "$state" = published ]; then
		check_published
		printf 'release %s is already published and its packages match checksums.txt; nothing was changed\n' "$version" >&2
		printf 'to update the Homebrew formula: scripts/release.sh --skip-tag %s\n' "$version" >&2
		exit 0
	fi
	release_outcome=unpublished
fi
if [ "$skip_tag" -eq 0 ] && [ "$dry_run" -eq 0 ]; then
	publish_release
fi

if [ -n "$checksums_file" ]; then
	printf '\nusing local checksums: %s\n' "$checksums_file" >&2
else

step "waiting for the published release (timeout ${WAIT_TIMEOUT}s)"
deadline=$(($(date +%s) + WAIT_TIMEOUT))
while :; do
	if gh release view "$version" --repo "$REPO_SLUG" --json isDraft,assets \
		--jq 'select(.isDraft == false) | [.assets[].name] | index("checksums.txt")' 2>/dev/null | grep -q '^[0-9]'; then
		printf 'release %s is published with checksums.txt\n' "$version" >&2
		break
	fi
	if [ "$(date +%s)" -ge "$deadline" ]; then
		die "timed out waiting for $version; check: gh run list --repo $REPO_SLUG"
	fi
	printf '  not published yet, retrying in %ss...\n' "$WAIT_INTERVAL" >&2
	sleep "$WAIT_INTERVAL"
done

fi

if [ "$skip_tap" -eq 1 ]; then
	printf '\nskipping the Homebrew tap update (--skip-tap)\n' >&2
	printf 'release %s is done: https://github.com/%s/releases/tag/%s\n' "$version" "$REPO_SLUG" "$version" >&2
	exit 0
fi

if [ -n "$checksums_file" ]; then
	cp "$checksums_file" "$workdir/checksums.txt"
else
	step "reading checksums.txt from $version"
	gh release download "$version" --repo "$REPO_SLUG" --pattern checksums.txt --dir "$workdir"
fi

sha_darwin_arm64=
sha_darwin_amd64=
sha_linux_arm64=
sha_linux_amd64=
for target in "${TAP_TARGETS[@]}"; do
	sha="$(sha_for "$workdir/checksums.txt" "kander-${target}.tar.gz")"
	eval "sha_$(printf '%s' "$target" | tr - _)=\$sha"
	printf '  kander-%s.tar.gz  %s\n' "$target" "$sha" >&2
done

if [ "$dry_run" -eq 1 ]; then
	mkdir -p "$workdir/tap/Formula"
else
	step "updating $TAP_SLUG"
	git clone --quiet --depth 1 "https://github.com/${TAP_SLUG}.git" "$workdir/tap"
	mkdir -p "$workdir/tap/Formula"
fi

asset_url() {
	printf 'https://github.com/%s/releases/download/%s/kander-%s.tar.gz' "$REPO_SLUG" "$version" "$1"
}

{
	cat <<EOF
class ${formula_class} < Formula
  desc "Kanban orchestration for multiple AI agents"
  homepage "https://github.com/${REPO_SLUG}"
  version "${bare_version}"
  license "MIT"
EOF
	if [ "$prerelease" -eq 1 ]; then
		printf '  conflicts_with "kander", because: "both install a kander executable"\n'
	fi
	cat <<EOF

  on_macos do
    on_arm do
      url "$(asset_url darwin-arm64)"
      sha256 "${sha_darwin_arm64}"
    end
    on_intel do
      url "$(asset_url darwin-amd64)"
      sha256 "${sha_darwin_amd64}"
    end
  end

  on_linux do
    on_arm do
      url "$(asset_url linux-arm64)"
      sha256 "${sha_linux_arm64}"
    end
    on_intel do
      url "$(asset_url linux-amd64)"
      sha256 "${sha_linux_amd64}"
    end
  end

  def install
    if OS.mac?
      prefix.install "Kander.app"
      bin.install_symlink prefix/"Kander.app/Contents/MacOS/kander"
    else
      bin.install "kander"
    end
  end

  test do
    assert_equal "kander ${bare_version}", shell_output("#{bin}/kander version").strip
  end
end
EOF
} >"$workdir/tap/${formula_file}"

if [ "$dry_run" -eq 1 ]; then
	step "formula ${formula_file} that would be written to $TAP_SLUG"
	cat "$workdir/tap/${formula_file}"
	exit 0
fi

git -C "$workdir/tap" add -- "${formula_file}"
if git -C "$workdir/tap" diff --cached --quiet -- "${formula_file}"; then
	printf 'formula already matches %s; nothing to push\n' "$version" >&2
else
	git -C "$workdir/tap" commit --quiet -m "${formula_name} ${bare_version}"
	git -C "$workdir/tap" push --quiet origin HEAD:main
	printf 'pushed formula for %s to %s\n' "$bare_version" "$TAP_SLUG" >&2
fi

step "done"
cat >&2 <<EOF
release:  https://github.com/${REPO_SLUG}/releases/tag/${version}
formula:  https://github.com/${TAP_SLUG}/blob/main/${formula_file}
verify:   brew update && brew install ${TAP_SLUG%/*}/tap/${formula_name}
EOF
