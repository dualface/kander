package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/rulespack"
)

type usageError struct{ error }

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "rulespack:", err)
		var uerr usageError
		if errors.As(err, &uerr) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return usageError{fmt.Errorf("usage: rulespack build|verify|inspect-release|select-commits|check-diff|validate-tag [flags]")}
	}
	switch args[0] {
	case "build":
		return runBuild(args[1:], stdout, stderr)
	case "verify":
		return runVerify(args[1:], stdout, stderr)
	case "inspect-release":
		return runInspectRelease(args[1:], stdout, stderr)
	case "select-commits":
		return runSelectCommits(args[1:], stdout, stderr)
	case "check-diff":
		return runCheckDiff(args[1:], stdout, stderr)
	case "validate-tag":
		return runValidateTag(args[1:], stdout, stderr)
	default:
		return usageError{fmt.Errorf("unknown command %q", args[0])}
	}
}

type goListPackage struct {
	EmbedFiles []string `json:"EmbedFiles"`
}

func embeddedRuleFiles(worktree string) ([]string, error) {
	cmd := exec.Command("go", "list", "-json", "./rules")
	cmd.Dir = worktree
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("go list -json ./rules: %v: %s", err, msg)
		}
		return nil, fmt.Errorf("go list -json ./rules: %w", err)
	}
	return parseEmbedFilesJSON(stdout.Bytes())
}

func parseEmbedFilesJSON(data []byte) ([]string, error) {
	var pkg goListPackage
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, fmt.Errorf("decode go list output: %w", err)
	}
	seen := make(map[string]struct{}, len(pkg.EmbedFiles))
	var out []string
	for _, raw := range pkg.EmbedFiles {
		name := filepath.ToSlash(raw)
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		if err := rulespack.ValidateRuleName(name); err != nil {
			return nil, err
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	slices.Sort(out)
	if len(out) == 0 {
		return nil, fmt.Errorf("no embedded .md files found in ./rules")
	}
	return out, nil
}

func checkMissingBaseFilesOnDisk(worktree string, baseFiles []string) error {
	rulesRoot := filepath.Join(worktree, "rules")
	var missing []string
	for _, name := range baseFiles {
		full := filepath.Join(rulesRoot, filepath.FromSlash(name))
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Errorf("missing embedded rule files from base tag: %s", strings.Join(missing, ", "))
	}
	return nil
}

func checkMissingBaseFiles(baseFiles, currentFiles []string) error {
	currentSet := make(map[string]struct{}, len(currentFiles))
	for _, name := range currentFiles {
		currentSet[name] = struct{}{}
	}
	var missing []string
	for _, name := range baseFiles {
		if _, ok := currentSet[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Errorf("missing embedded rule files from base tag: %s", strings.Join(missing, ", "))
	}
	return nil
}

func readEmbeddedRules(worktree string, names []string) (map[string][]byte, error) {
	files := make(map[string][]byte, len(names))
	rulesRoot := filepath.Join(worktree, "rules")
	for _, name := range names {
		full := filepath.Join(rulesRoot, filepath.FromSlash(name))
		info, err := os.Lstat(full)
		if err != nil {
			return nil, fmt.Errorf("stat rule file %q: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("rule file %q is not a regular file", name)
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("read rule file %q: %w", name, err)
		}
		files[name] = data
	}
	return files, nil
}

func readLineList(path string) ([]string, error) {
	if path == "" {
		return []string{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var lines []string
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lines = append(lines, trimmed)
	}
	if lines == nil {
		return []string{}, nil
	}
	return lines, nil
}

func isValidHexCommit(sha string) bool {
	if len(sha) != 40 {
		return false
	}
	for i := range len(sha) {
		c := sha[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

type buildOutput struct {
	AssetName string `json:"asset_name"`
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	FileCount int    `json:"file_count"`
	Size      int    `json:"size"`
}

func runBuild(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rulespack build", flag.ContinueOnError)
	fs.SetOutput(stderr)
	worktree := fs.String("worktree", "", "worktree directory containing applied rules")
	baseEmbed := fs.String("base-embed", "", "JSON file from go list -json ./rules at base tag")
	rulesVersion := fs.String("rules-version", "", "rules version without leading v")
	revision := fs.Int("revision", 0, "revision number (>= 1)")
	minKanderVersion := fs.String("min-kander-version", "", "minimum Kander version (defaults to rules-version)")
	baseCommit := fs.String("base-commit", "", "full 40-char commit SHA of base tag")
	sourceCommitsFile := fs.String("source-commits", "", "file with applied commit SHAs, one per line")
	notesFile := fs.String("notes", "", "changelog markdown file (required, non-empty)")
	createdAt := fs.String("created-at", "", "RFC 3339 timestamp (defaults to current UTC time)")
	outDir := fs.String("out-dir", "", "output directory for the rules package archive")
	format := fs.String("format", "json", "output format: json or kv")
	if err := fs.Parse(args); err != nil {
		return usageError{err}
	}
	if *worktree == "" || *baseEmbed == "" || *rulesVersion == "" || *revision < 1 || *baseCommit == "" || *notesFile == "" || *outDir == "" {
		return usageError{fmt.Errorf("build requires -worktree, -base-embed, -rules-version, -revision (>=1), -base-commit, -notes, and -out-dir")}
	}
	if err := rulespack.ValidateReleaseVersion(*rulesVersion); err != nil {
		return fmt.Errorf("invalid -rules-version: %w", err)
	}
	minVer := cmp.Or(*minKanderVersion, *rulesVersion)
	if err := rulespack.ValidateReleaseVersion(minVer); err != nil {
		return fmt.Errorf("invalid -min-kander-version: %w", err)
	}
	baseSHA := strings.ToLower(strings.TrimSpace(*baseCommit))
	if !isValidHexCommit(baseSHA) {
		return fmt.Errorf("invalid -base-commit %q: expected 40-char lowercase hex SHA", *baseCommit)
	}
	notesBytes, err := os.ReadFile(*notesFile)
	if err != nil {
		return fmt.Errorf("read -notes file: %w", err)
	}
	notesText := strings.TrimSpace(string(notesBytes))
	if notesText == "" {
		return fmt.Errorf("-notes file %q is empty", *notesFile)
	}
	ts := cmp.Or(strings.TrimSpace(*createdAt), time.Now().UTC().Format(time.RFC3339))
	if _, err := time.Parse(time.RFC3339, ts); err != nil {
		return fmt.Errorf("invalid -created-at %q: %w", ts, err)
	}
	sourceCommits, err := readLineList(*sourceCommitsFile)
	if err != nil {
		return fmt.Errorf("read -source-commits: %w", err)
	}
	for i, sha := range sourceCommits {
		lower := strings.ToLower(sha)
		if !isValidHexCommit(lower) {
			return fmt.Errorf("invalid source commit %q", sha)
		}
		sourceCommits[i] = lower
	}
	baseEmbedData, err := os.ReadFile(*baseEmbed)
	if err != nil {
		return fmt.Errorf("read -base-embed: %w", err)
	}
	baseFiles, err := parseEmbedFilesJSON(baseEmbedData)
	if err != nil {
		return fmt.Errorf("parse -base-embed: %w", err)
	}
	if err := checkMissingBaseFilesOnDisk(*worktree, baseFiles); err != nil {
		return err
	}
	currentFiles, err := embeddedRuleFiles(*worktree)
	if err != nil {
		return err
	}
	if err := checkMissingBaseFiles(baseFiles, currentFiles); err != nil {
		return err
	}
	files, err := readEmbeddedRules(*worktree, currentFiles)
	if err != nil {
		return err
	}
	assetName, err := rulespack.AssetName(*rulesVersion, *revision)
	if err != nil {
		return err
	}
	manifest := rulespack.Manifest{
		Schema:           rulespack.SchemaVersion,
		RulesVersion:     *rulesVersion,
		Revision:         *revision,
		MinKanderVersion: minVer,
		CreatedAt:        ts,
		BaseCommit:       baseSHA,
		SourceCommits:    sourceCommits,
		Changelog:        notesText,
	}
	archive, digest, err := rulespack.Pack(manifest, files)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	outPath := filepath.Join(*outDir, assetName)
	if err := os.WriteFile(outPath, archive, 0o644); err != nil {
		return err
	}
	res := buildOutput{
		AssetName: assetName,
		Path:      outPath,
		SHA256:    digest,
		FileCount: len(files),
		Size:      len(archive),
	}
	if *format == "kv" {
		fmt.Fprintf(stdout, "asset_name=%s\npath=%s\nsha256=%s\nfile_count=%d\nsize=%d\n",
			res.AssetName, res.Path, res.SHA256, res.FileCount, res.Size)
		return nil
	}
	enc := json.NewEncoder(stdout)
	return enc.Encode(res)
}

func normalizeDigest(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	trimmed, _ = strings.CutPrefix(trimmed, "sha256:")
	if !rulespack.IsValidSHA256(trimmed) {
		return "", fmt.Errorf("invalid sha256 digest %q", raw)
	}
	return trimmed, nil
}

type verifyManifestOutput struct {
	Manifest      rulespack.Manifest `json:"manifest"`
	PackageSHA256 string             `json:"package_sha256"`
}

func runVerify(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rulespack verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	archivePath := fs.String("archive", "", "rules package .tar.gz path")
	sha256Flag := fs.String("sha256", "", "expected sha256 hex digest (optional sha256: prefix)")
	rulesVersion := fs.String("rules-version", "", "expected rules_version")
	revision := fs.Int("revision", 0, "expected revision")
	baseCommit := fs.String("base-commit", "", "expected base_commit")
	compareWorktree := fs.String("compare-worktree", "", "worktree whose embedded rules must match manifest.files")
	compareBaseEmbed := fs.String("compare-base-embed", "", "base tag go list JSON to ensure no base file is missing")
	printManifest := fs.Bool("print-manifest", false, "print manifest and sha256 as JSON")
	printSourceCommits := fs.Bool("print-source-commits", false, "print source_commits one per line")
	if err := fs.Parse(args); err != nil {
		return usageError{err}
	}
	if *archivePath == "" || *sha256Flag == "" {
		return usageError{fmt.Errorf("verify requires -archive and -sha256")}
	}
	wantHex, err := normalizeDigest(*sha256Flag)
	if err != nil {
		return err
	}
	f, err := os.Open(*archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	pkg, err := rulespack.Read(f, wantHex)
	if err != nil {
		return err
	}
	if *rulesVersion != "" && pkg.Manifest.RulesVersion != *rulesVersion {
		return fmt.Errorf("manifest rules_version %q does not match expected %q", pkg.Manifest.RulesVersion, *rulesVersion)
	}
	if *revision > 0 && pkg.Manifest.Revision != *revision {
		return fmt.Errorf("manifest revision %d does not match expected %d", pkg.Manifest.Revision, *revision)
	}
	if *baseCommit != "" && !strings.EqualFold(pkg.Manifest.BaseCommit, strings.TrimSpace(*baseCommit)) {
		return fmt.Errorf("manifest base_commit %q does not match expected %q", pkg.Manifest.BaseCommit, *baseCommit)
	}
	if *compareWorktree != "" {
		var baseFiles []string
		if *compareBaseEmbed != "" {
			baseData, err := os.ReadFile(*compareBaseEmbed)
			if err != nil {
				return fmt.Errorf("read -compare-base-embed: %w", err)
			}
			baseFiles, err = parseEmbedFilesJSON(baseData)
			if err != nil {
				return fmt.Errorf("parse -compare-base-embed: %w", err)
			}
			if err := checkMissingBaseFilesOnDisk(*compareWorktree, baseFiles); err != nil {
				return err
			}
		}
		currentFiles, err := embeddedRuleFiles(*compareWorktree)
		if err != nil {
			return err
		}
		if len(baseFiles) > 0 {
			if err := checkMissingBaseFiles(baseFiles, currentFiles); err != nil {
				return err
			}
		}
		rebuiltFiles, err := readEmbeddedRules(*compareWorktree, currentFiles)
		if err != nil {
			return err
		}
		rebuiltHashes := make(map[string]string, len(rebuiltFiles))
		for name, data := range rebuiltFiles {
			rebuiltHashes[name] = rulespack.SHA256Hex(data)
		}
		if err := compareFileHashes(pkg.Manifest.Files, rebuiltHashes); err != nil {
			return err
		}
	}
	if *printSourceCommits {
		for _, sha := range pkg.Manifest.SourceCommits {
			if _, err := fmt.Fprintln(stdout, sha); err != nil {
				return err
			}
		}
	}
	if *printManifest {
		out := verifyManifestOutput{
			Manifest:      pkg.Manifest,
			PackageSHA256: pkg.SHA256,
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}
	return nil
}

func compareFileHashes(want, got map[string]string) error {
	var diffs []string
	allNames := make(map[string]struct{}, len(want)+len(got))
	for name := range want {
		allNames[name] = struct{}{}
	}
	for name := range got {
		allNames[name] = struct{}{}
	}
	for _, name := range slices.Sorted(maps.Keys(allNames)) {
		w, okW := want[name]
		g, okG := got[name]
		switch {
		case okW && !okG:
			diffs = append(diffs, fmt.Sprintf("missing in rebuilt tree: %s", name))
		case !okW && okG:
			diffs = append(diffs, fmt.Sprintf("extra in rebuilt tree: %s", name))
		case w != g:
			diffs = append(diffs, fmt.Sprintf("hash mismatch for %s (archive=%s rebuilt=%s)", name, w, g))
		}
	}
	if len(diffs) > 0 {
		return fmt.Errorf("rebuilt rules content differs from archive manifest:\n  %s", strings.Join(diffs, "\n  "))
	}
	return nil
}

type releaseAssetJSON struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

type releaseViewJSON struct {
	IsDraft bool               `json:"isDraft"`
	Draft   bool               `json:"draft"`
	Assets  []releaseAssetJSON `json:"assets"`
}

func parseRulesTagRevision(tagPrefix, rawTag string) (int, bool) {
	rest, ok := strings.CutPrefix(rawTag, tagPrefix)
	if !ok || len(rest) == 0 || rest[0] == '0' {
		return 0, false
	}
	for i := range len(rest) {
		if rest[i] < '0' || rest[i] > '9' {
			return 0, false
		}
	}
	rev, err := strconv.Atoi(rest)
	if err != nil || rev < 1 {
		return 0, false
	}
	return rev, true
}

func parseTagRevisionsFile(path, releaseTag string) (map[int]string, error) {
	revs := map[int]string{}
	if path == "" {
		return revs, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	prefix := "rules-" + releaseTag + "-r"
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		tagName := trimmed
		if fields := strings.Fields(trimmed); len(fields) >= 2 && strings.HasPrefix(fields[1], "refs/tags/") {
			tagName = strings.TrimPrefix(fields[1], "refs/tags/")
			if strings.HasSuffix(tagName, "^{}") {
				continue
			}
		} else {
			tagName = strings.TrimPrefix(tagName, "refs/tags/")
		}
		if rev, ok := parseRulesTagRevision(prefix, tagName); ok {
			revs[rev] = tagName
		}
	}
	return revs, nil
}

func parseReleaseTag(tag string) (string, error) {
	bare, ok := strings.CutPrefix(tag, "v")
	if !ok {
		return "", fmt.Errorf("release tag %q must start with 'v'", tag)
	}
	if err := rulespack.ValidateReleaseVersion(bare); err != nil {
		return "", fmt.Errorf("tag %q is not a valid release version: %w", tag, err)
	}
	return bare, nil
}

func runInspectRelease(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rulespack inspect-release", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tag := fs.String("tag", "", "release tag (e.g. v2.0.8)")
	releaseJSONPath := fs.String("release-json", "", "path to gh release view --json isDraft,assets output")
	remoteTagsPath := fs.String("remote-tags", "", "path to git ls-remote tags output")
	localTagsPath := fs.String("local-tags", "", "path to git tag --list output")
	assetLookup := fs.String("asset", "", "if set, output the validated sha256 digest of this asset")
	if err := fs.Parse(args); err != nil {
		return usageError{err}
	}
	if *tag == "" || *releaseJSONPath == "" {
		return usageError{fmt.Errorf("inspect-release requires -tag and -release-json")}
	}
	bareVersion, err := parseReleaseTag(*tag)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(*releaseJSONPath)
	if err != nil {
		return fmt.Errorf("read -release-json: %w", err)
	}
	var rel releaseViewJSON
	if err := json.Unmarshal(data, &rel); err != nil {
		return fmt.Errorf("decode release JSON: %w", err)
	}
	if rel.IsDraft || rel.Draft {
		return fmt.Errorf("release %s is still a draft", *tag)
	}
	if *assetLookup != "" {
		for _, a := range rel.Assets {
			if a.Name == *assetLookup {
				if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(a.Digest)), "sha256:") {
					return fmt.Errorf("asset %s on release %s has no valid sha256 digest (%q)", *assetLookup, *tag, a.Digest)
				}
				hexDigest, err := normalizeDigest(a.Digest)
				if err != nil {
					return fmt.Errorf("asset %s on release %s has invalid digest: %w", *assetLookup, *tag, err)
				}
				_, err = fmt.Fprintln(stdout, hexDigest)
				return err
			}
		}
		return fmt.Errorf("asset %s not found on release %s", *assetLookup, *tag)
	}

	remoteTagRevs, err := parseTagRevisionsFile(*remoteTagsPath, *tag)
	if err != nil {
		return fmt.Errorf("read -remote-tags: %w", err)
	}
	localTagRevs, err := parseTagRevisionsFile(*localTagsPath, *tag)
	if err != nil {
		return fmt.Errorf("read -local-tags: %w", err)
	}

	maxRev := 0
	for rev := range remoteTagRevs {
		maxRev = max(maxRev, rev)
	}
	for rev := range localTagRevs {
		maxRev = max(maxRev, rev)
	}

	type assetInfo struct {
		rev    int
		name   string
		digest string
	}
	var untagged []assetInfo
	for _, a := range rel.Assets {
		ver, rev, ok := rulespack.ParseAssetName(a.Name)
		if !ok || ver != bareVersion {
			continue
		}
		maxRev = max(maxRev, rev)
		if _, hasRemoteTag := remoteTagRevs[rev]; !hasRemoteTag {
			untagged = append(untagged, assetInfo{rev: rev, name: a.Name, digest: a.Digest})
		}
	}
	slices.SortFunc(untagged, func(a, b assetInfo) int {
		return cmp.Compare(a.rev, b.rev)
	})

	if len(untagged) > 1 {
		names := make([]string, len(untagged))
		for i, u := range untagged {
			names[i] = u.name
		}
		return fmt.Errorf("multiple rules package assets on release %s lack matching remote tags: %s", *tag, strings.Join(names, ", "))
	}
	if len(untagged) == 1 {
		u := untagged[0]
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(u.digest)), "sha256:") {
			return fmt.Errorf("untagged asset %s on release %s has no valid sha256 digest (%q)", u.name, *tag, u.digest)
		}
		hexDigest, err := normalizeDigest(u.digest)
		if err != nil {
			return fmt.Errorf("untagged asset %s on release %s has invalid digest: %w", u.name, *tag, err)
		}
		fmt.Fprintf(stdout, "mode=recover\n")
		fmt.Fprintf(stdout, "rules_version=%s\n", bareVersion)
		fmt.Fprintf(stdout, "recover_revision=%d\n", u.rev)
		fmt.Fprintf(stdout, "recover_asset=%s\n", u.name)
		fmt.Fprintf(stdout, "recover_sha256=%s\n", hexDigest)
		return nil
	}

	fmt.Fprintf(stdout, "mode=publish\n")
	fmt.Fprintf(stdout, "rules_version=%s\n", bareVersion)
	fmt.Fprintf(stdout, "next_revision=%d\n", maxRev+1)
	return nil
}

func gitOutput(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, msg)
		}
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return stdout.Bytes(), nil
}

func isMarkdownPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown")
}

func splitNullPaths(raw []byte) []string {
	var paths []string
	for part := range bytes.SplitSeq(raw, []byte{0}) {
		if len(part) == 0 {
			continue
		}
		paths = append(paths, string(part))
	}
	return paths
}

func runSelectCommits(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rulespack select-commits", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "git repository directory")
	base := fs.String("base", "", "base commit or tag")
	head := fs.String("head", "", "target head ref (e.g. origin/main)")
	selectedOut := fs.String("selected-out", "", "output file for selected commit SHAs")
	skippedOut := fs.String("skipped-out", "", "output file for skipped commit SHAs")
	if err := fs.Parse(args); err != nil {
		return usageError{err}
	}
	if *repo == "" || *base == "" || *head == "" || *selectedOut == "" || *skippedOut == "" {
		return usageError{fmt.Errorf("select-commits requires -repo, -base, -head, -selected-out, and -skipped-out")}
	}
	revRange := *base + ".." + *head
	rawNonMerges, err := gitOutput(*repo, "rev-list", "--reverse", "--topo-order", "--no-merges", revRange)
	if err != nil {
		return err
	}
	var selected, skipped []string
	for line := range strings.SplitSeq(string(rawNonMerges), "\n") {
		sha := strings.TrimSpace(line)
		if sha == "" {
			continue
		}
		rawPaths, err := gitOutput(*repo, "diff-tree", "--no-commit-id", "--name-only", "-r", "--root", "--no-renames", "-z", sha)
		if err != nil {
			return err
		}
		paths := splitNullPaths(rawPaths)
		if len(paths) == 0 {
			continue
		}
		touchesRules := false
		allMarkdown := true
		for _, p := range paths {
			if strings.HasPrefix(p, "rules/") {
				touchesRules = true
			}
			if !isMarkdownPath(p) {
				allMarkdown = false
			}
		}
		if !touchesRules {
			continue
		}
		if allMarkdown {
			selected = append(selected, sha)
		} else {
			skipped = append(skipped, sha)
		}
	}

	rawMerges, err := gitOutput(*repo, "rev-list", "--reverse", "--topo-order", "--merges", revRange)
	if err != nil {
		return err
	}
	for line := range strings.SplitSeq(string(rawMerges), "\n") {
		sha := strings.TrimSpace(line)
		if sha == "" {
			continue
		}
		rawPaths, err := gitOutput(*repo, "diff-tree", "--no-commit-id", "--name-only", "-r", "--cc", "--no-renames", "-z", sha)
		if err != nil {
			return err
		}
		for _, p := range splitNullPaths(rawPaths) {
			if strings.HasPrefix(p, "rules/") {
				skipped = append(skipped, sha)
				break
			}
		}
	}

	if err := writeLines(*selectedOut, selected); err != nil {
		return err
	}
	if err := writeLines(*skippedOut, skipped); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "selected=%d\nskipped=%d\n", len(selected), len(skipped))
	return err
}

func writeLines(path string, lines []string) error {
	var buf strings.Builder
	for _, line := range lines {
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	return os.WriteFile(path, []byte(buf.String()), 0o600)
}

func runValidateTag(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rulespack validate-tag", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tag := fs.String("tag", "", "release tag (e.g. v2.0.8)")
	if err := fs.Parse(args); err != nil {
		return usageError{err}
	}
	if *tag == "" {
		return usageError{fmt.Errorf("validate-tag requires -tag")}
	}
	bare, err := parseReleaseTag(*tag)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, bare)
	return err
}

func runCheckDiff(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rulespack check-diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	worktree := fs.String("worktree", "", "worktree directory")
	base := fs.String("base", "", "base commit SHA")
	baseEmbed := fs.String("base-embed", "", "optional base tag go list JSON to check for missing embedded files")
	if err := fs.Parse(args); err != nil {
		return usageError{err}
	}
	if *worktree == "" || *base == "" {
		return usageError{fmt.Errorf("check-diff requires -worktree and -base")}
	}
	statusOut, err := gitOutput(*worktree, "status", "--porcelain")
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(statusOut)) > 0 {
		return fmt.Errorf("worktree is not clean:\n%s", strings.TrimSpace(string(statusOut)))
	}
	rawDiff, err := gitOutput(*worktree, "diff", "--raw", "--no-renames", "-z", *base, "HEAD")
	if err != nil {
		return err
	}
	tokens := splitNullPaths(rawDiff)
	if len(tokens)%2 != 0 {
		return fmt.Errorf("unexpected git diff --raw -z output")
	}
	var bad []string
	for i := 0; i < len(tokens); i += 2 {
		meta := tokens[i]
		p := tokens[i+1]
		fields := strings.Fields(meta)
		if len(fields) < 5 {
			return fmt.Errorf("unexpected git diff entry %q for %q", meta, p)
		}
		newMode := fields[1]
		if !strings.HasPrefix(p, "rules/") || !strings.HasSuffix(p, ".md") {
			bad = append(bad, fmt.Sprintf("%s (outside rules/*.md)", p))
			continue
		}
		if newMode != "000000" && newMode != "100644" && newMode != "100755" {
			bad = append(bad, fmt.Sprintf("%s (disallowed mode %s)", p, newMode))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("generated content has disallowed differences from base tag:\n  %s", strings.Join(bad, "\n  "))
	}
	if *baseEmbed != "" {
		baseData, err := os.ReadFile(*baseEmbed)
		if err != nil {
			return fmt.Errorf("read -base-embed: %w", err)
		}
		baseFiles, err := parseEmbedFilesJSON(baseData)
		if err != nil {
			return fmt.Errorf("parse -base-embed: %w", err)
		}
		if err := checkMissingBaseFilesOnDisk(*worktree, baseFiles); err != nil {
			return err
		}
		currentFiles, err := embeddedRuleFiles(*worktree)
		if err != nil {
			return err
		}
		if err := checkMissingBaseFiles(baseFiles, currentFiles); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(stdout, "changed=%d\n", len(tokens)/2)
	return err
}
