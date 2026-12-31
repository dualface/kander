package rulespack

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/version"
)

const (
	SchemaVersion     = 1
	VersionFileName   = "kander-rules-version.json"
	StateFileName     = "kander-rules-state.json"
	ManifestEntryName = "manifest.json"
	RulesPrefix       = "rules/"
	AssetPrefix       = "kander-rules-"
	AssetSuffix       = ".tar.gz"

	MaxArchiveSize  int64 = 8 << 20
	MaxUnpackedSize int64 = 32 << 20
	MaxFileSize     int64 = 2 << 20
	MaxFileCount          = 1000

	maxDecompressedStream int64 = MaxUnpackedSize + (MaxFileCount+2)*4096
)

var (
	ErrDigestMismatch    = errors.New("rules package digest mismatch")
	ErrInvalidPackage    = errors.New("invalid rules package")
	ErrUnsupportedSchema = fmt.Errorf("%w: unsupported schema", ErrInvalidPackage)
	ErrOversized         = errors.New("rules package exceeds limit")
)

var gitDescribeSuffixRE = regexp.MustCompile(`-\d+-g[0-9a-fA-F]+$`)

type Manifest struct {
	Schema           int               `json:"schema"`
	RulesVersion     string            `json:"rules_version"`
	Revision         int               `json:"revision"`
	MinKanderVersion string            `json:"min_kander_version"`
	CreatedAt        string            `json:"created_at"`
	BaseCommit       string            `json:"base_commit"`
	SourceCommits    []string          `json:"source_commits"`
	Changelog        string            `json:"changelog"`
	Files            map[string]string `json:"files"`
}

func (m Manifest) DisplayVersion() string {
	return DisplayVersion(m.RulesVersion, m.Revision)
}

func (m Manifest) Validate() error {
	if m.Schema != SchemaVersion {
		return fmt.Errorf("%w %d", ErrUnsupportedSchema, m.Schema)
	}
	if err := ValidateReleaseVersion(m.RulesVersion); err != nil {
		return fmt.Errorf("%w: invalid rules_version: %v", ErrInvalidPackage, err)
	}
	if m.Revision < 1 {
		return fmt.Errorf("%w: invalid revision %d", ErrInvalidPackage, m.Revision)
	}
	if err := ValidateReleaseVersion(m.MinKanderVersion); err != nil {
		return fmt.Errorf("%w: invalid min_kander_version: %v", ErrInvalidPackage, err)
	}
	if strings.TrimSpace(m.CreatedAt) == "" {
		return fmt.Errorf("%w: missing created_at", ErrInvalidPackage)
	}
	if _, err := time.Parse(time.RFC3339, m.CreatedAt); err != nil {
		return fmt.Errorf("%w: invalid created_at %q: %v", ErrInvalidPackage, m.CreatedAt, err)
	}
	if err := validateFilesMap(m.Files); err != nil {
		return err
	}
	return nil
}

type Package struct {
	Manifest Manifest
	Files    map[string][]byte
	SHA256   string
}

type VersionFile struct {
	Schema           int               `json:"schema"`
	RulesVersion     string            `json:"rules_version"`
	Revision         int               `json:"revision"`
	MinKanderVersion string            `json:"min_kander_version"`
	PackageSHA256    string            `json:"package_sha256"`
	Files            map[string]string `json:"files"`
}

func (v VersionFile) DisplayVersion() string {
	return DisplayVersion(v.RulesVersion, v.Revision)
}

func (v VersionFile) Validate() error {
	if v.Schema != SchemaVersion {
		return fmt.Errorf("%w: version file schema %d", ErrUnsupportedSchema, v.Schema)
	}
	if err := ValidateReleaseVersion(v.RulesVersion); err != nil {
		return fmt.Errorf("%w: invalid rules_version: %v", ErrInvalidPackage, err)
	}
	if v.Revision < 1 {
		return fmt.Errorf("%w: invalid revision %d", ErrInvalidPackage, v.Revision)
	}
	if err := ValidateReleaseVersion(v.MinKanderVersion); err != nil {
		return fmt.Errorf("%w: invalid min_kander_version: %v", ErrInvalidPackage, err)
	}
	if !IsValidSHA256(v.PackageSHA256) {
		return fmt.Errorf("%w: invalid package_sha256", ErrInvalidPackage)
	}
	if err := validateFilesMap(v.Files); err != nil {
		return err
	}
	return nil
}

func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func IsValidSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for i := range len(value) {
		c := value[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func DisplayVersion(rulesVersion string, revision int) string {
	return fmt.Sprintf("%s-r%d", rulesVersion, revision)
}

func AssetName(rulesVersion string, revision int) (string, error) {
	if err := ValidateReleaseVersion(rulesVersion); err != nil {
		return "", err
	}
	if revision < 1 {
		return "", fmt.Errorf("invalid revision %d", revision)
	}
	return AssetPrefix + DisplayVersion(rulesVersion, revision) + AssetSuffix, nil
}

func ParseAssetName(name string) (string, int, bool) {
	if strings.ContainsAny(name, `/\`) {
		return "", 0, false
	}
	trimmed, ok := strings.CutPrefix(name, AssetPrefix)
	if !ok {
		return "", 0, false
	}
	trimmed, ok = strings.CutSuffix(trimmed, AssetSuffix)
	if !ok {
		return "", 0, false
	}
	idx := strings.LastIndex(trimmed, "-r")
	if idx <= 0 || idx+2 >= len(trimmed) {
		return "", 0, false
	}
	rulesVer := trimmed[:idx]
	revStr := trimmed[idx+2:]
	if revStr[0] == '0' {
		return "", 0, false
	}
	for i := range len(revStr) {
		if revStr[i] < '0' || revStr[i] > '9' {
			return "", 0, false
		}
	}
	rev, err := strconv.Atoi(revStr)
	if err != nil || rev < 1 {
		return "", 0, false
	}
	if ValidateReleaseVersion(rulesVer) != nil {
		return "", 0, false
	}
	expected, err := AssetName(rulesVer, rev)
	if err != nil || expected != name {
		return "", 0, false
	}
	return rulesVer, rev, true
}

func IsDevVersion(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if version.IsDev(trimmed) || !version.Valid(trimmed) {
		return true
	}
	base, _, _ := strings.Cut(trimmed, "+")
	return gitDescribeSuffixRE.MatchString(base)
}

func ValidateReleaseVersion(raw string) error {
	if raw == "" || raw != strings.TrimSpace(raw) {
		return fmt.Errorf("empty or padded version %q", raw)
	}
	if strings.HasPrefix(raw, "v") || strings.HasPrefix(raw, "V") {
		return fmt.Errorf("version %q must not have a leading v", raw)
	}
	if strings.ContainsAny(raw, `/\+`) {
		return fmt.Errorf("version %q contains disallowed characters", raw)
	}
	if IsDevVersion(raw) {
		return fmt.Errorf("version %q is a development or invalid version", raw)
	}
	return nil
}

func ValidateRuleName(name string) error {
	if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || path.Clean(name) != name {
		return fmt.Errorf("invalid rule file name %q", name)
	}
	if strings.ContainsRune(name, '\x00') {
		return fmt.Errorf("invalid rule file name %q", name)
	}
	if len(name) >= 2 && name[1] == ':' && ((name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z')) {
		return fmt.Errorf("invalid rule file name %q", name)
	}
	for segment := range strings.SplitSeq(name, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("invalid rule file name %q", name)
		}
	}
	if !strings.HasSuffix(name, ".md") {
		return fmt.Errorf("rule file name must end with .md: %q", name)
	}
	return nil
}

func Applicable(runningVersion, rulesVersion string, revision int, minKanderVersion string) bool {
	if IsDevVersion(runningVersion) {
		return false
	}
	if ValidateReleaseVersion(rulesVersion) != nil || ValidateReleaseVersion(minKanderVersion) != nil {
		return false
	}
	if revision < 1 {
		return false
	}
	cmpRules := version.Compare(rulesVersion, runningVersion)
	if cmpRules < 0 {
		return false
	}
	if version.Compare(runningVersion, minKanderVersion) < 0 {
		return false
	}
	return cmpRules > 0 || revision >= 1
}

func CompareVersions(rulesA string, revA int, rulesB string, revB int) int {
	if c := version.Compare(rulesA, rulesB); c != 0 {
		return c
	}
	return cmp.Compare(revA, revB)
}

func ParseVersionFile(data []byte) (VersionFile, error) {
	var vf VersionFile
	if err := json.Unmarshal(data, &vf); err != nil {
		return VersionFile{}, fmt.Errorf("%w: decode version file: %v", ErrInvalidPackage, err)
	}
	if err := vf.Validate(); err != nil {
		return VersionFile{}, err
	}
	return vf, nil
}

type rulesStateSnapshot struct {
	Files   map[string]string `json:"files"`
	Pending map[string]string `json:"pending"`
}

func ActiveVersionFile(runningVersion string, versionData, stateData []byte) (VersionFile, bool) {
	if len(versionData) == 0 || len(stateData) == 0 {
		return VersionFile{}, false
	}
	vf, err := ParseVersionFile(versionData)
	if err != nil {
		return VersionFile{}, false
	}
	if !Applicable(runningVersion, vf.RulesVersion, vf.Revision, vf.MinKanderVersion) {
		return VersionFile{}, false
	}
	var state rulesStateSnapshot
	if err := json.Unmarshal(stateData, &state); err != nil {
		return VersionFile{}, false
	}
	if len(state.Pending) > 0 || len(state.Files) == 0 {
		return VersionFile{}, false
	}
	if !maps.Equal(vf.Files, state.Files) {
		return VersionFile{}, false
	}
	return vf, true
}

func validateFilesMap(files map[string]string) error {
	if len(files) == 0 {
		return fmt.Errorf("%w: files map is empty", ErrInvalidPackage)
	}
	if len(files) > MaxFileCount {
		return fmt.Errorf("%w: file count %d exceeds %d", ErrOversized, len(files), MaxFileCount)
	}
	seenFold := make(map[string]string, len(files))
	for name, digest := range files {
		if err := ValidateRuleName(name); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidPackage, err)
		}
		lower := strings.ToLower(name)
		if prev, dup := seenFold[lower]; dup {
			return fmt.Errorf("%w: case-colliding rule file names %q and %q", ErrInvalidPackage, prev, name)
		}
		seenFold[lower] = name
		if !IsValidSHA256(digest) {
			return fmt.Errorf("%w: invalid sha256 for %q", ErrInvalidPackage, name)
		}
	}
	return nil
}

func Pack(manifest Manifest, files map[string][]byte) ([]byte, string, error) {
	if manifest.Schema == 0 {
		manifest.Schema = SchemaVersion
	}
	if manifest.Schema != SchemaVersion {
		return nil, "", fmt.Errorf("%w %d", ErrUnsupportedSchema, manifest.Schema)
	}
	if len(files) == 0 {
		return nil, "", fmt.Errorf("%w: no files to pack", ErrInvalidPackage)
	}
	if len(files) > MaxFileCount {
		return nil, "", fmt.Errorf("%w: file count %d exceeds %d", ErrOversized, len(files), MaxFileCount)
	}
	names := slices.Sorted(maps.Keys(files))
	fileHashes := make(map[string]string, len(names))
	var totalUnpacked int64
	for _, name := range names {
		if err := ValidateRuleName(name); err != nil {
			return nil, "", fmt.Errorf("%w: %v", ErrInvalidPackage, err)
		}
		data := files[name]
		if int64(len(data)) > MaxFileSize {
			return nil, "", fmt.Errorf("%w: file %q size %d exceeds %d", ErrOversized, name, len(data), MaxFileSize)
		}
		totalUnpacked += int64(len(data))
		if totalUnpacked > MaxUnpackedSize {
			return nil, "", fmt.Errorf("%w: unpacked size exceeds %d", ErrOversized, MaxUnpackedSize)
		}
		fileHashes[name] = SHA256Hex(data)
	}
	m := manifest
	m.Files = fileHashes
	if m.SourceCommits == nil {
		m.SourceCommits = []string{}
	} else {
		m.SourceCommits = slices.Clone(m.SourceCommits)
	}
	if err := m.Validate(); err != nil {
		return nil, "", err
	}
	manifestBytes, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, "", err
	}
	manifestBytes = append(manifestBytes, '\n')
	if int64(len(manifestBytes)) > MaxFileSize {
		return nil, "", fmt.Errorf("%w: manifest size %d exceeds %d", ErrOversized, len(manifestBytes), MaxFileSize)
	}
	totalUnpacked += int64(len(manifestBytes))
	if totalUnpacked > MaxUnpackedSize {
		return nil, "", fmt.Errorf("%w: unpacked size exceeds %d", ErrOversized, MaxUnpackedSize)
	}
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	gw.Header.ModTime = time.Time{}
	gw.Header.OS = 255
	tw := tar.NewWriter(gw)
	writeEntry := func(entryName string, data []byte) error {
		hdr := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     entryName,
			Size:     int64(len(data)),
			Mode:     0o644,
			ModTime:  time.Unix(0, 0).UTC(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := writeEntry(ManifestEntryName, manifestBytes); err != nil {
		return nil, "", err
	}
	for _, name := range names {
		if err := writeEntry(RulesPrefix+name, files[name]); err != nil {
			return nil, "", err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, "", err
	}
	if err := gw.Close(); err != nil {
		return nil, "", err
	}
	archive := buf.Bytes()
	if int64(len(archive)) > MaxArchiveSize {
		return nil, "", fmt.Errorf("%w: archive size %d exceeds %d", ErrOversized, len(archive), MaxArchiveSize)
	}
	return archive, SHA256Hex(archive), nil
}

func Read(r io.Reader, expectedSHA256 string) (*Package, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil reader", ErrInvalidPackage)
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxArchiveSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > MaxArchiveSize {
		return nil, fmt.Errorf("%w: archive size exceeds %d", ErrOversized, MaxArchiveSize)
	}
	return Parse(data, expectedSHA256)
}

func Parse(archive []byte, expectedSHA256 string) (*Package, error) {
	if int64(len(archive)) > MaxArchiveSize {
		return nil, fmt.Errorf("%w: archive size %d exceeds %d", ErrOversized, len(archive), MaxArchiveSize)
	}
	want := strings.ToLower(strings.TrimSpace(expectedSHA256))
	actual := SHA256Hex(archive)
	if !IsValidSHA256(want) || actual != want {
		return nil, fmt.Errorf("%w: expected %q, got %q", ErrDigestMismatch, want, actual)
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("%w: open gzip: %v", ErrInvalidPackage, err)
	}
	defer gz.Close()
	gz.Multistream(false)

	limited := &io.LimitedReader{R: gz, N: maxDecompressedStream + 1}
	tr := tar.NewReader(limited)

	var (
		manifest      Manifest
		hasManifest   bool
		totalUnpacked int64
		files         = map[string][]byte{}
	)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if limited.N == 0 {
			return nil, fmt.Errorf("%w: decompressed stream exceeds limit", ErrOversized)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: read tar entry: %v", ErrInvalidPackage, err)
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("%w: entry %q is not a regular file", ErrInvalidPackage, hdr.Name)
		}
		if hdr.Size < 0 || hdr.Size > MaxFileSize {
			return nil, fmt.Errorf("%w: entry %q size %d exceeds %d", ErrOversized, hdr.Name, hdr.Size, MaxFileSize)
		}
		data, err := io.ReadAll(io.LimitReader(tr, MaxFileSize+1))
		if err != nil {
			if limited.N == 0 {
				return nil, fmt.Errorf("%w: decompressed stream exceeds limit", ErrOversized)
			}
			return nil, fmt.Errorf("%w: read entry %q: %v", ErrInvalidPackage, hdr.Name, err)
		}
		if int64(len(data)) > MaxFileSize {
			return nil, fmt.Errorf("%w: entry %q exceeds %d bytes", ErrOversized, hdr.Name, MaxFileSize)
		}
		totalUnpacked += int64(len(data))
		if totalUnpacked > MaxUnpackedSize {
			return nil, fmt.Errorf("%w: unpacked size exceeds %d", ErrOversized, MaxUnpackedSize)
		}
		if !hasManifest {
			if hdr.Name != ManifestEntryName {
				return nil, fmt.Errorf("%w: first archive entry must be %s, got %q", ErrInvalidPackage, ManifestEntryName, hdr.Name)
			}
			var header struct {
				Schema int `json:"schema"`
			}
			if err := json.Unmarshal(data, &header); err != nil {
				return nil, fmt.Errorf("%w: decode manifest: %v", ErrInvalidPackage, err)
			}
			if header.Schema != SchemaVersion {
				return nil, fmt.Errorf("%w %d", ErrUnsupportedSchema, header.Schema)
			}
			if err := json.Unmarshal(data, &manifest); err != nil {
				return nil, fmt.Errorf("%w: decode manifest: %v", ErrInvalidPackage, err)
			}
			if err := manifest.Validate(); err != nil {
				return nil, err
			}
			hasManifest = true
			continue
		}
		rel, ok := strings.CutPrefix(hdr.Name, RulesPrefix)
		if !ok {
			return nil, fmt.Errorf("%w: unexpected archive entry %q", ErrInvalidPackage, hdr.Name)
		}
		if err := ValidateRuleName(rel); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidPackage, err)
		}
		if _, dup := files[rel]; dup {
			return nil, fmt.Errorf("%w: duplicate archive entry %q", ErrInvalidPackage, hdr.Name)
		}
		if len(files) >= MaxFileCount {
			return nil, fmt.Errorf("%w: file count exceeds %d", ErrOversized, MaxFileCount)
		}
		wantHash, listed := manifest.Files[rel]
		if !listed {
			return nil, fmt.Errorf("%w: archive contains file %q not listed in manifest", ErrInvalidPackage, rel)
		}
		if gotHash := SHA256Hex(data); gotHash != wantHash {
			return nil, fmt.Errorf("%w: hash mismatch for %q", ErrInvalidPackage, rel)
		}
		files[rel] = data
	}
	if !hasManifest {
		return nil, fmt.Errorf("%w: missing %s", ErrInvalidPackage, ManifestEntryName)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("%w: invalid gzip trailer: %v", ErrInvalidPackage, err)
	}
	if len(files) != len(manifest.Files) {
		for name := range manifest.Files {
			if _, ok := files[name]; !ok {
				return nil, fmt.Errorf("%w: manifest lists missing file %q", ErrInvalidPackage, name)
			}
		}
	}
	return &Package{
		Manifest: manifest,
		Files:    files,
		SHA256:   actual,
	}, nil
}
