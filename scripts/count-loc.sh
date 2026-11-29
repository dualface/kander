#!/usr/bin/env bash
# count-loc.sh counts the effective lines of code of this repository: the source files Git
# tracks, without build output (untracked or ignored, so never listed by Git), third-party
# code, generated code, and test fixtures. Per language it prints files, blank lines, comment
# lines, and code lines; Go production code and Go tests are separate rows.
#
# Usage: scripts/count-loc.sh [--list] [path...]
#   --list   print every counted file with its language and code lines, then the table
#   path...  limit the count to these paths (Git pathspecs), for example internal/ cmd/
#
# Excluded:
#   - files Git does not track (build output, local tools, kanban/, worktrees/)
#   - third-party code: any path with a vendor/, third_party/, or node_modules/ component,
#     and minified *.min.js / *.min.css
#   - generated code: a file whose first 20 lines hold "Code generated ... DO NOT EDIT"
#   - test fixtures: any path with a testdata/ component
#   - everything that is not a programming language: Markdown, JSON, images, documents,
#     go.mod / go.sum, golden files
#
# Comment detection is line based: a line is a comment when, after leading white space, it
# starts with the language's line comment or lies inside a block comment; a shebang line is code.
# A comment marker inside a string is not recognized, and Python docstrings count as code, so
# the counts are close, not exact (Go matches cloc).
set -euo pipefail

list=0
paths=()
for arg in "$@"; do
	case "$arg" in
	--list) list=1 ;;
	-h | --help)
		sed -n '2,24p' "$0" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*) paths+=("$arg") ;;
	esac
done

root=$(git rev-parse --show-toplevel)
cd "$root"

# language prints the language of a path, or nothing for a file that is not code.
language() {
	local path=$1 base=${1##*/}
	case "$base" in
	Makefile | *.mk) echo Makefile; return ;;
	esac
	case "$path" in
	*_test.go) echo "Go (test)" ;;
	*.go) echo Go ;;
	*.lean) echo Lean ;;
	*.sh | *.bash | *.zsh) echo Shell ;;
	*.py) echo Python ;;
	*.js | *.mjs | *.cjs) echo JavaScript ;;
	*.ts) echo TypeScript ;;
	*.css) echo CSS ;;
	*.ps1) echo PowerShell ;;
	*.cmd | *.bat) echo Batch ;;
	*.yml | *.yaml) echo YAML ;;
	*.tmpl) echo Template ;;
	esac
}

# excluded reports a third-party, fixture, or generated file.
excluded() {
	local path=$1
	case "/$path" in
	*/vendor/* | */third_party/* | */node_modules/* | */testdata/* | *.min.js | *.min.css) return 0 ;;
	esac
	head -n 20 -- "$path" 2>/dev/null | grep -Eq 'Code generated .*DO NOT EDIT' && return 0
	return 1
}

# Collect "<language>\t<path>" for every counted file.
files=$(mktemp)
trap 'rm -f "$files"' EXIT
git ls-files -z -- "${paths[@]+"${paths[@]}"}" | while IFS= read -r -d '' path; do
	[ -f "$path" ] || continue
	lang=$(language "$path")
	[ -n "$lang" ] || continue
	excluded "$path" && continue
	printf '%s\t%s\n' "$lang" "$path"
done >"$files"

if [ ! -s "$files" ]; then
	echo "no source files matched" >&2
	exit 1
fi

# The awk program reads the file list, then each file, and keeps per-language totals.
awk -F '\t' -v list="$list" '
function style(lang) {
	if (lang ~ /^Go/ || lang == "JavaScript" || lang == "TypeScript") return "c"
	if (lang == "CSS") return "css"
	if (lang == "Lean") return "lean"
	if (lang == "PowerShell") return "ps"
	if (lang == "Batch") return "bat"
	if (lang == "Template") return "tmpl"
	return "hash"
}
# classify returns "blank", "comment", or "code" for one line, keeping block state in inblock.
function classify(line, st,    t, opener, closer, i) {
	t = line
	sub(/^[ \t\r]+/, "", t)
	sub(/[ \t\r]+$/, "", t)
	if (st == "c" || st == "css") { opener = "/*"; closer = "*/" }
	else if (st == "lean") { opener = "/-"; closer = "-/" }
	else if (st == "ps") { opener = "<#"; closer = "#>" }
	else if (st == "tmpl") { opener = "{{/*"; closer = "*/}}" }
	else { opener = ""; closer = "" }
	if (inblock) {
		if (t == "") return "blank"
		i = index(t, closer)
		if (i == 0) return "comment"
		inblock = 0
		t = substr(t, i + length(closer))
		sub(/^[ \t]+/, "", t)
		return (t == "") ? "comment" : "code"
	}
	if (t == "") return "blank"
	if (st == "c" && substr(t, 1, 2) == "//") return "comment"
	if (st == "lean" && substr(t, 1, 2) == "--") return "comment"
	if (st == "hash" && lineno == 1 && substr(t, 1, 2) == "#!") return "code"
	if ((st == "hash" || st == "ps") && substr(t, 1, 1) == "#" && substr(t, 1, 2) != "#>") return "comment"
	if (st == "bat" && (toupper(substr(t, 1, 4)) == "REM " || toupper(t) == "REM" || substr(t, 1, 2) == "::")) return "comment"
	if (opener != "" && substr(t, 1, length(opener)) == opener) {
		i = index(substr(t, length(opener) + 1), closer)
		if (i == 0) { inblock = 1; return "comment" }
		t = substr(t, length(opener) + i + length(closer))
		sub(/^[ \t]+/, "", t)
		return (t == "") ? "comment" : "code"
	}
	return "code"
}
{
	lang = $1; path = $2
	st = style(lang); inblock = 0
	b = 0; c = 0; k = 0; lineno = 0
	while ((getline line < path) > 0) {
		lineno++
		kind = classify(line, st)
		if (kind == "blank") b++
		else if (kind == "comment") c++
		else k++
	}
	close(path)
	nfiles[lang]++; blank[lang] += b; comment[lang] += c; code[lang] += k
	if (list) printf "%-12s %7d  %s\n", lang, k, path
}
END {
	if (list) print ""
	n = 0
	for (lang in nfiles) order[++n] = lang
	# Sort by code lines, largest first.
	for (i = 2; i <= n; i++) {
		v = order[i]
		for (j = i - 1; j >= 1 && code[order[j]] < code[v]; j--) order[j + 1] = order[j]
		order[j + 1] = v
	}
	fmt = "%-12s %8s %10s %10s %10s\n"
	printf fmt, "Language", "Files", "Blank", "Comment", "Code"
	printf fmt, "--------", "-----", "-----", "-------", "----"
	for (i = 1; i <= n; i++) {
		lang = order[i]
		printf fmt, lang, nfiles[lang], blank[lang], comment[lang], code[lang]
		tf += nfiles[lang]; tb += blank[lang]; tc += comment[lang]; tk += code[lang]
		if (lang !~ /\(test\)$/) pk += code[lang]
	}
	printf fmt, "--------", "-----", "-----", "-------", "----"
	printf fmt, "Total", tf, tb, tc, tk
	printf "\nCode without tests: %d lines (Go tests: %d)\n", pk, code["Go (test)"]
}
' "$files"
