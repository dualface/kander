#!/usr/bin/env bash

set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/release-build.sh
. "$script_dir/release-build.sh"

TAP_SLUG=dualface/homebrew-tap
RELEASE_BRANCH=main
TAP_TARGETS=(darwin-arm64 darwin-amd64 linux-arm64 linux-amd64)

skip_tag=0
skip_tap=0
skip_tests=0
resume=0
dry_run=0
checksums_file=
tap_dir=

usage() {
	cat >&2 <<EOF
usage: scripts/release.sh [options] <version>

  <version>      release tag v2.Y.Z (from main, updates Formula/kander.rb and
                 advances Formula/kander-beta.rb when behind)
                 or v2.Y.Z-alpha|beta|rc.N (from main, advances
                 Formula/kander-beta.rb when higher)

Pushes the tag, waits for the Release workflow to build it, signs and notarizes the macOS
packages with scripts/sign-macos.sh, publishes the GitHub Release, and updates
the Homebrew formulas. KANDER_SIGN_HOST must name the macOS signing host.
KANDER_NOTARY_PROFILE must name its notarytool keychain profile.

options:
  --resume       the tag is already pushed and its release is not published yet:
                 start again from the packages the workflow built; when the
                 release is already published, only check its packages
  --skip-tag     only wait for the published release and update the tap
  --skip-tap     tag and release only, leave the Homebrew formulas alone
  --no-test      skip the release gate check before tagging (the check needs a
                 successful release-gate.yml run on the commit to tag)
  --dry-run      touch nothing: no tag, no push; print target formulas or skip
                 reasons instead
  --checksums F  read checksums from local file F instead of downloading them
                 (implies --dry-run; for offline formula checks)
  --tap-dir DIR  with --dry-run: compare against existing formulas under DIR
                 without cloning or modifying it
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
	--tap-dir)
		shift
		[ $# -gt 0 ] || die "--tap-dir needs a directory"
		tap_dir="$1"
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
if [ -n "$tap_dir" ] && [ "$dry_run" -ne 1 ]; then
	die "--tap-dir needs --dry-run"
fi
if [ "$resume" -eq 1 ] && [ $((skip_tag + dry_run)) -gt 0 ]; then
	die "--resume cannot be combined with --skip-tag, --dry-run, --checksums, or --tap-dir"
fi

if ! [[ "$version" =~ ^v2\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-(alpha|beta|rc)\.(0|[1-9][0-9]*))?$ ]]; then
	die "version must look like v2.0.0 or v2.0.0-beta.1, got: $version"
fi
bare_version="${version#v}"

prerelease=0
case "$version" in
*-*) prerelease=1 ;;
esac

for tool in git awk; do
	command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done
if [ -z "$checksums_file" ]; then
	command -v gh >/dev/null 2>&1 || die "missing required tool: gh"
	gh auth status >/dev/null 2>&1 || die "gh is not authenticated; run: gh auth login"
fi

caller_pwd="$PWD"
if [ -n "$checksums_file" ] && [[ "$checksums_file" != /* ]]; then
	checksums_file="$caller_pwd/$checksums_file"
fi
if [ -n "$tap_dir" ] && [[ "$tap_dir" != /* ]]; then
	tap_dir="$caller_pwd/$tap_dir"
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
if [ -n "$tap_dir" ] && [ ! -d "$tap_dir" ]; then
	die "no such tap directory: $tap_dir"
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

read_formula_version() {
	local file="$1"
	LC_ALL=C awk -v sq="'" '
	{
		sub(/\r$/, "")
		if ($0 ~ /^[ \t]*version([ \t]|\(|$)/) {
			count++
			line = $0
		}
	}
	END {
		if (count == 0) {
			print "ERR:missing version line"
			exit 0
		}
		if (count > 1) {
			print "ERR:multiple version lines"
			exit 0
		}
		if (line ~ /^[ \t]*version[ \t]+"[^"]+"[ \t]*$/) {
			sub(/^[ \t]*version[ \t]+"/, "", line)
			sub(/"[ \t]*$/, "", line)
			print "OK:" line
			exit 0
		}
		if (line ~ ("^[ \t]*version[ \t]+" sq "[^" sq "]+" sq "[ \t]*$")) {
			sub("^[ \t]*version[ \t]+" sq, "", line)
			sub(sq "[ \t]*$", "", line)
			print "OK:" line
			exit 0
		}
		print "ERR:unrecognized version line"
	}' <"$file"
}

semver_compare() {
	SEMVER_A="$1" SEMVER_B="$2" LC_ALL=C awk '
	function valid_uint(s) {
		return (s ~ /^(0|[1-9][0-9]*)$/)
	}
	function cmp_uint(x, y) {
		if (length(x) != length(y)) return (length(x) < length(y)) ? -1 : 1
		if (x == y) return 0
		return (x < y) ? -1 : 1
	}
	function parse(v, out,    dash, core, pre, ncore, npre, i, id, out_core, out_pre) {
		if (v == "" || index(v, "+") > 0) return 0
		dash = index(v, "-")
		if (dash > 0) {
			core = substr(v, 1, dash - 1)
			pre = substr(v, dash + 1)
			if (pre == "") return 0
		} else {
			core = v
			pre = ""
		}
		ncore = split(core, out_core, ".")
		if (ncore != 3) return 0
		if (!valid_uint(out_core[1]) || !valid_uint(out_core[2]) || !valid_uint(out_core[3])) return 0
		out["major"] = out_core[1]
		out["minor"] = out_core[2]
		out["patch"] = out_core[3]
		if (pre != "") {
			npre = split(pre, out_pre, ".")
			out["npre"] = npre
			for (i = 1; i <= npre; i++) {
				id = out_pre[i]
				if (id !~ /^[0-9A-Za-z-]+$/) return 0
				if (id ~ /^[0-9]+$/ && !valid_uint(id)) return 0
				out["pre_" i] = id
			}
		} else {
			out["npre"] = 0
		}
		return 1
	}
	BEGIN {
		a = ENVIRON["SEMVER_A"]
		b = ENVIRON["SEMVER_B"]
		if (!parse(a, va)) exit 2
		if (!parse(b, vb)) exit 3
		c = cmp_uint(va["major"], vb["major"])
		if (c != 0) { print c; exit 0 }
		c = cmp_uint(va["minor"], vb["minor"])
		if (c != 0) { print c; exit 0 }
		c = cmp_uint(va["patch"], vb["patch"])
		if (c != 0) { print c; exit 0 }
		if (va["npre"] == 0 && vb["npre"] == 0) { print 0; exit 0 }
		if (va["npre"] == 0) { print 1; exit 0 }
		if (vb["npre"] == 0) { print -1; exit 0 }
		lim = (va["npre"] < vb["npre"]) ? va["npre"] : vb["npre"]
		for (i = 1; i <= lim; i++) {
			ia = va["pre_" i]
			ib = vb["pre_" i]
			na = (ia ~ /^[0-9]+$/)
			nb = (ib ~ /^[0-9]+$/)
			if (na && nb) {
				c = cmp_uint(ia, ib)
			} else if (na != nb) {
				c = na ? -1 : 1
			} else {
				c = (ia == ib) ? 0 : ((ia < ib) ? -1 : 1)
			}
			if (c != 0) { print c; exit 0 }
		}
		if (va["npre"] < vb["npre"]) print -1
		else if (va["npre"] > vb["npre"]) print 1
		else print 0
	}'
}

asset_url() {
	printf 'https://github.com/%s/releases/download/%s/kander-%s.tar.gz' "$REPO_SLUG" "$version" "$1"
}

render_formula() {
	local formula_class="$1" with_conflicts="$2" out_file="$3"
	{
		cat <<EOF
class ${formula_class} < Formula
  desc "Kanban orchestration for multiple AI agents"
  homepage "https://github.com/${REPO_SLUG}"
  version "${bare_version}"
  license "MIT"
EOF
		if [ "$with_conflicts" -eq 1 ]; then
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
	} >"$out_file"
}

check_rules_package_commits() {
	local target_commit="$1" tag body in_section line sha rest missing=()
	while IFS= read -r tag; do
		[ -n "$tag" ] || continue
		body="$(git for-each-ref --format='%(contents)' "refs/tags/$tag")"
		in_section=0
		while IFS= read -r line; do
			line="${line%$'\r'}"
			if [ "$in_section" -eq 1 ]; then
				if [[ "$line" =~ ^-[[:space:]]+([0-9a-fA-F]{7,40})([[:space:]]|$) ]]; then
					sha="${BASH_REMATCH[1]}"
					if ! git merge-base --is-ancestor "$sha" "$target_commit" 2>/dev/null; then
						missing+=("$tag: $sha")
					fi
					continue
				elif [[ "$line" =~ ^[[:space:]]*$ ]]; then
					in_section=0
					continue
				elif [[ "$line" =~ ^[A-Za-z0-9_-]+: ]]; then
					in_section=0
				fi
			fi
			case "$line" in
			source_commits:*)
				in_section=1
				rest="${line#source_commits:}"
				for sha in $rest; do
					sha="${sha%,}"
					if [[ "$sha" =~ ^[0-9a-fA-F]{7,40}$ ]]; then
						if ! git merge-base --is-ancestor "$sha" "$target_commit" 2>/dev/null; then
							missing+=("$tag: $sha")
						fi
					fi
				done
				;;
			esac
		done <<<"$body"
	done < <(git tag --list 'rules-v*')
	if [ "${#missing[@]}" -gt 0 ]; then
		printf 'error: commit %s is missing source_commits from published rules packages; no tag was created:\n' "$target_commit" >&2
		printf '  %s\n' "${missing[@]}" >&2
		exit 1
	fi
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
	if ! (printf '%s\n' "$changelog_head" | grep -Fq "## $version — " &&
		printf '%s\n' "$changelog_head" | grep -Eq ' — [0-9]{4}-[0-9]{2}-[0-9]{2}$'); then
		die "the top section of CHANGELOG.md is '${changelog_head:-<none>}'; add '## $version — YYYY-MM-DD' covering every user-visible change since the previous tag, commit it on $RELEASE_BRANCH, and push $RELEASE_BRANCH"
	fi

	if git rev-parse -q --verify "refs/tags/$version" >/dev/null; then
		die "tag $version already exists locally"
	fi
	if [ -n "$(git ls-remote --tags origin "refs/tags/$version")" ]; then
		die "tag $version already exists on origin"
	fi

	step "checking rules package source commits are included in $local_head"
	check_rules_package_commits "$local_head"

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
		printf 'to update the Homebrew formulas: scripts/release.sh --skip-tag %s\n' "$version" >&2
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
	cp "$checksums_file" "$workdir/checksums.txt" || die "could not copy checksums file: $checksums_file"
else
	step "reading checksums.txt from $version"
	gh release download "$version" --repo "$REPO_SLUG" --pattern checksums.txt --dir "$workdir" ||
		die "could not download checksums.txt from release $version"
fi
[ -f "$workdir/checksums.txt" ] || die "checksums.txt is missing for release $version"

sha_darwin_arm64=
sha_darwin_amd64=
sha_linux_arm64=
sha_linux_amd64=
for target in "${TAP_TARGETS[@]}"; do
	sha="$(sha_for "$workdir/checksums.txt" "kander-${target}.tar.gz")"
	case "$target" in
	darwin-arm64) sha_darwin_arm64="$sha" ;;
	darwin-amd64) sha_darwin_amd64="$sha" ;;
	linux-arm64) sha_linux_arm64="$sha" ;;
	linux-amd64) sha_linux_amd64="$sha" ;;
	esac
	printf '  kander-%s.tar.gz  %s\n' "$target" "$sha" >&2
done

mkdir -p "$workdir/rendered"

tap_root=
if [ "$dry_run" -eq 1 ]; then
	tap_root="$tap_dir"
else
	step "updating $TAP_SLUG"
	git clone --quiet --depth 1 "https://github.com/${TAP_SLUG}.git" "$workdir/tap" ||
		die "could not clone $TAP_SLUG"
	tap_root="$workdir/tap"
fi

channel_names=(kander kander-beta)
channel_classes=(Kander KanderBeta)
channel_conflicts=(0 1)

plan_names=()
plan_files=()
plan_actions=()
plan_summaries=()
plan_rendered=()

for idx in "${!channel_names[@]}"; do
	ch_name="${channel_names[$idx]}"
	ch_class="${channel_classes[$idx]}"
	ch_conflicts="${channel_conflicts[$idx]}"
	ch_file="Formula/${ch_name}.rb"
	rendered_file="$workdir/rendered/${ch_name}.rb"

	if [ "$prerelease" -eq 1 ] && [ "$ch_name" = kander ]; then
		plan_names+=("$ch_name")
		plan_files+=("$ch_file")
		plan_actions+=(skip)
		plan_summaries+=("skipped: prerelease only updates Formula/kander-beta.rb")
		plan_rendered+=("")
		continue
	fi

	render_formula "$ch_class" "$ch_conflicts" "$rendered_file"

	if [ -z "$tap_root" ]; then
		plan_names+=("$ch_name")
		plan_files+=("$ch_file")
		plan_actions+=(render)
		plan_summaries+=("render ${bare_version}")
		plan_rendered+=("$rendered_file")
		continue
	fi

	existing_path="$tap_root/$ch_file"
	if [ ! -e "$existing_path" ] && [ ! -L "$existing_path" ]; then
		plan_names+=("$ch_name")
		plan_files+=("$ch_file")
		plan_actions+=(create)
		plan_summaries+=("create ${bare_version}")
		plan_rendered+=("$rendered_file")
		continue
	fi

	if [ -L "$existing_path" ]; then
		die "cannot identify version in ${ch_file}: symlink is not supported"
	fi
	if [ ! -f "$existing_path" ] || [ ! -r "$existing_path" ]; then
		die "cannot identify version in ${ch_file}: not a readable regular file"
	fi

	parsed="$(read_formula_version "$existing_path")" || die "could not read ${ch_file}"
	case "$parsed" in
	OK:*) current_version="${parsed#OK:}" ;;
	ERR:*) die "cannot identify version in ${ch_file}: ${parsed#ERR:}" ;;
	*) die "cannot identify version in ${ch_file}: unexpected parser output" ;;
	esac

	cmp_status=0
	cmp_result="$(semver_compare "$bare_version" "$current_version")" || cmp_status=$?
	if [ "$cmp_status" -eq 2 ]; then
		die "invalid candidate semver version: $bare_version"
	elif [ "$cmp_status" -eq 3 ]; then
		die "cannot identify version in ${ch_file}: invalid semver version '$current_version'"
	elif [ "$cmp_status" -ne 0 ]; then
		die "could not compare versions for ${ch_file}"
	fi

	case "$cmp_result" in
	-1)
		plan_names+=("$ch_name")
		plan_files+=("$ch_file")
		plan_actions+=(skip)
		plan_summaries+=("skipped: existing version ${current_version} is ahead of ${bare_version}")
		plan_rendered+=("")
		;;
	0)
		if cmp -s "$rendered_file" "$existing_path"; then
			plan_names+=("$ch_name")
			plan_files+=("$ch_file")
			plan_actions+=(skip)
			plan_summaries+=("skipped: already matches ${bare_version}")
			plan_rendered+=("")
		else
			plan_names+=("$ch_name")
			plan_files+=("$ch_file")
			plan_actions+=(update)
			plan_summaries+=("refresh ${bare_version}")
			plan_rendered+=("$rendered_file")
		fi
		;;
	1)
		plan_names+=("$ch_name")
		plan_files+=("$ch_file")
		plan_actions+=(update)
		plan_summaries+=("update ${current_version} -> ${bare_version}")
		plan_rendered+=("$rendered_file")
		;;
	*) die "unexpected version comparison result for ${ch_file}: $cmp_result" ;;
	esac
done

if [ "$dry_run" -eq 1 ]; then
	step "dry run tap plan for $TAP_SLUG ($version)"
	printed=0
	for idx in "${!plan_files[@]}"; do
		printf '  %s: %s\n' "${plan_files[$idx]}" "${plan_summaries[$idx]}" >&2
		if [ "${plan_actions[$idx]}" != skip ]; then
			if [ "$printed" -gt 0 ]; then
				printf '\n'
			fi
			printf -- '----- %s -----\n' "${plan_files[$idx]}"
			cat "${plan_rendered[$idx]}"
			printed=$((printed + 1))
		fi
	done
	exit 0
fi

staged_files=()
staged_names=()
for idx in "${!plan_files[@]}"; do
	printf '  %s: %s\n' "${plan_files[$idx]}" "${plan_summaries[$idx]}" >&2
	if [ "${plan_actions[$idx]}" != skip ]; then
		mkdir -p "$workdir/tap/Formula"
		cp "${plan_rendered[$idx]}" "$workdir/tap/${plan_files[$idx]}" ||
			die "could not write ${plan_files[$idx]}"
		staged_files+=("${plan_files[$idx]}")
		staged_names+=("${plan_names[$idx]}")
	fi
done

if [ "${#staged_files[@]}" -eq 0 ]; then
	printf 'no Homebrew formula changes needed for %s; nothing to push\n' "$version" >&2
else
	git -C "$workdir/tap" add -- "${staged_files[@]}" || die "could not stage Homebrew formulas"
	if git -C "$workdir/tap" diff --cached --quiet -- "${staged_files[@]}"; then
		printf 'no Homebrew formula changes needed for %s; nothing to push\n' "$version" >&2
		staged_names=()
	else
		commit_label=""
		for name in "${staged_names[@]}"; do
			if [ -n "$commit_label" ]; then
				commit_label="${commit_label}, ${name}"
			else
				commit_label="$name"
			fi
		done
		commit_msg="${commit_label} ${bare_version}"
		git -C "$workdir/tap" commit --quiet -m "$commit_msg" ||
			die "could not commit Homebrew formula update ($commit_msg)"
		if ! git -C "$workdir/tap" push --quiet origin HEAD:main; then
			die "could not push ${commit_msg} to $TAP_SLUG; the remote tap may have advanced concurrently (nothing was overwritten). Rerun: scripts/release.sh --skip-tag $version"
		fi
		printf 'pushed %s to %s\n' "$commit_msg" "$TAP_SLUG" >&2
	fi
fi

step "done"
printf 'release:  https://github.com/%s/releases/tag/%s\n' "$REPO_SLUG" "$version" >&2
for idx in "${!plan_files[@]}"; do
	printf 'formula:  %s (%s)\n' "${plan_files[$idx]}" "${plan_summaries[$idx]}" >&2
done
if [ "${#staged_names[@]}" -gt 0 ]; then
	for name in "${staged_names[@]}"; do
		printf 'verify:   brew update && brew install %s/tap/%s\n' "${TAP_SLUG%/*}" "$name" >&2
	done
fi
