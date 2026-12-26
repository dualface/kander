#!/usr/bin/env bash
# shellcheck disable=SC2034

REPO_SLUG=dualface/kander
PACKAGES=(
	kander-darwin-amd64.tar.gz
	kander-darwin-arm64.tar.gz
	kander-linux-amd64.tar.gz
	kander-linux-arm64.tar.gz
	kander-windows-amd64.zip
	kander-windows-arm64.zip
)
BUILD_WORKFLOW=release.yml
BUILD_ARTIFACT=kander-release
WAIT_TIMEOUT=1200
WAIT_INTERVAL=15

die() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

sha256_of() {
	local sum
	if command -v sha256sum >/dev/null 2>&1; then
		sum="$(sha256sum <"$1")" || return 1
	else
		sum="$(shasum -a 256 <"$1")" || return 1
	fi
	sum="${sum%% *}"
	[[ "$sum" =~ ^[0-9a-f]{64}$ ]] || return 1
	printf '%s\n' "$sum"
}

sha_for() {
	local file="$1" name="$2" sha
	sha="$(awk -v want="$name" '
		$2 == want || $2 == "*" want {
			if (found++) exit 2
			value = $1
		}
		END {
			if (found == 1) print value
			else exit 1
		}' "$file")" || die "expected exactly one checksum for $name in checksums.txt"
	[[ "$sha" =~ ^[0-9a-f]{64}$ ]] || die "invalid checksum for $name in checksums.txt"
	printf '%s' "$sha"
}

check_package() {
	local dir="$1" checksums="$2" name="$3" want got
	[ -f "$dir/$name" ] || die "$name is missing"
	want="$(sha_for "$checksums" "$name")" || exit 1
	got="$(sha256_of "$dir/$name")" || die "could not hash $name"
	[ "$got" = "$want" ] || die "$name does not match checksums.txt"
}

check_packages() {
	local dir="$1" name
	[ -f "$dir/checksums.txt" ] || die "checksums.txt is missing"
	for name in "${PACKAGES[@]}"; do check_package "$dir" "$dir/checksums.txt" "$name"; done
}

find_build() {
	local tag="$1" commit="$2" deadline runs row status conclusion
	deadline=$(($(date +%s) + WAIT_TIMEOUT))
	while :; do
		runs="$(gh run list --repo "$REPO_SLUG" --workflow "$BUILD_WORKFLOW" --event push --branch "$tag" --commit "$commit" \
			--limit 20 --json databaseId,headSha,headBranch,status,conclusion \
			--jq '.[] | [.databaseId, .headSha, .headBranch, .status, .conclusion] | @tsv')" ||
			die "could not query the $BUILD_WORKFLOW runs of $tag"
		row="$(printf '%s\n' "$runs" | awk -F '\t' -v head="$commit" -v tag="$tag" \
			'$2 == head && $3 == tag { print $1, $4, $5; exit }')"
		read -r build_run status conclusion <<<"$row" || true
		if [ "$status" = completed ]; then
			[ "$conclusion" = success ] ||
				die "the build of $tag ended with $conclusion: https://github.com/$REPO_SLUG/actions/runs/$build_run"
			return
		fi
		[ "$(date +%s)" -lt "$deadline" ] ||
			die "timed out waiting for the build of $tag; check: gh run list --repo $REPO_SLUG"
		printf '  still building, retrying in %ss...\n' "$WAIT_INTERVAL" >&2
		sleep "$WAIT_INTERVAL"
	done
}

download_build() {
	local tag="$1" dir="$2" commit expired
	commit="$(git ls-remote origin "refs/tags/$tag" "refs/tags/$tag^{}" | awk -v ref="refs/tags/$tag" '
		$2 == ref { value = $1 }
		$2 == ref "^{}" { peeled = $1 }
		END { print (peeled != "" ? peeled : value) }')" || die "could not read tag $tag from origin"
	[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || die "tag $tag does not exist on origin"

	printf 'waiting for the build of %s at %s (timeout %ss)\n' "$tag" "$commit" "$WAIT_TIMEOUT" >&2
	find_build "$tag" "$commit"
	printf 'built: https://github.com/%s/actions/runs/%s\n' "$REPO_SLUG" "$build_run" >&2

	expired="$(gh api "repos/$REPO_SLUG/actions/runs/$build_run/artifacts" \
		--jq ".artifacts[] | select(.name == \"$BUILD_ARTIFACT\") | .expired")" ||
		die "could not read the artifacts of run $build_run"
	[ "$expired" = false ] ||
		die "artifact $BUILD_ARTIFACT of run $build_run has expired or is missing; build it again with: gh run rerun $build_run --repo $REPO_SLUG"
	mkdir "$dir"
	gh run download "$build_run" --repo "$REPO_SLUG" --name "$BUILD_ARTIFACT" --dir "$dir" ||
		die "could not download artifact $BUILD_ARTIFACT of run $build_run"
	check_packages "$dir"
}
