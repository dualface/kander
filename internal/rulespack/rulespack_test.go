package rulespack

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func sampleManifest() Manifest {
	return Manifest{
		Schema:           SchemaVersion,
		RulesVersion:     "2.1.0",
		Revision:         1,
		MinKanderVersion: "2.1.0",
		CreatedAt:        "2026-12-31T10:00:00Z",
		BaseCommit:       "546ee573317e6fe345e68bd050ae6341caf993f8",
		SourceCommits:    []string{"1111111111111111111111111111111111111111"},
		Changelog:        "- Tighten rule wording.\n",
	}
}

func sampleFiles() map[string][]byte {
	return map[string][]byte{
		"KANDER-AGENTS.md":         []byte("# Entry\n"),
		"snippets/execute-core.md": []byte("# Core\n"),
	}
}

type rawTarEntry struct {
	hdr  *tar.Header
	body []byte
}

func buildRawTarGz(t *testing.T, entries []rawTarEntry) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, entry := range entries {
		hdr := *entry.hdr
		if hdr.Typeflag == tar.TypeReg && hdr.Size == 0 && len(entry.body) > 0 {
			hdr.Size = int64(len(entry.body))
		}
		if hdr.Mode == 0 {
			hdr.Mode = 0o644
		}
		testassert.NoErr(t, tw.WriteHeader(&hdr))
		if len(entry.body) > 0 {
			_, err := tw.Write(entry.body)
			testassert.NoErr(t, err)
		}
	}
	testassert.NoErr(t, tw.Close())
	testassert.NoErr(t, gw.Close())
	data := buf.Bytes()
	return data, SHA256Hex(data)
}

func mustMarshalManifest(t *testing.T, m any) []byte {
	t.Helper()
	data, err := json.Marshal(m)
	testassert.NoErr(t, err)
	return data
}

func TestPackDeterministicAndRoundTrip(t *testing.T) {
	m := sampleManifest()
	files := sampleFiles()

	archive1, sha1, err := Pack(m, files)
	testassert.NoErr(t, err)
	archive2, sha2, err := Pack(m, files)
	testassert.NoErr(t, err)
	testassert.True(t, bytes.Equal(archive1, archive2), "Pack output must be byte-for-byte deterministic")
	testassert.Eq(t, sha1, sha2)
	testassert.Eq(t, sha1, SHA256Hex(archive1))

	pkg, err := Parse(archive1, sha1)
	testassert.NoErr(t, err)
	testassert.Eq(t, pkg.SHA256, sha1)
	testassert.Eq(t, pkg.Manifest.Schema, SchemaVersion)
	testassert.Eq(t, pkg.Manifest.RulesVersion, m.RulesVersion)
	testassert.Eq(t, pkg.Manifest.Revision, m.Revision)
	testassert.Eq(t, pkg.Manifest.MinKanderVersion, m.MinKanderVersion)
	testassert.Eq(t, pkg.Manifest.CreatedAt, m.CreatedAt)
	testassert.Eq(t, pkg.Manifest.BaseCommit, m.BaseCommit)
	testassert.DeepEq(t, pkg.Manifest.SourceCommits, m.SourceCommits)
	testassert.Eq(t, pkg.Manifest.Changelog, m.Changelog)
	testassert.DeepEq(t, pkg.Files, files)

	viaRead, err := Read(bytes.NewReader(archive1), sha1)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, viaRead, pkg)

	archive3, sha3, err := Pack(pkg.Manifest, pkg.Files)
	testassert.NoErr(t, err)
	testassert.True(t, bytes.Equal(archive1, archive3), "re-packing parsed package must be byte-for-byte identical")
	testassert.Eq(t, sha3, sha1)
}

func TestParseRejectsInvalidInputs(t *testing.T) {
	validArchive, validSHA, err := Pack(sampleManifest(), sampleFiles())
	testassert.NoErr(t, err)

	t.Run("digest mismatch", func(t *testing.T) {
		wrongSHA := strings.Repeat("0", 64)
		_, err := Parse(validArchive, wrongSHA)
		testassert.True(t, errors.Is(err, ErrDigestMismatch), "got %v", err)
		_, err = Parse(validArchive, "")
		testassert.True(t, errors.Is(err, ErrDigestMismatch), "got %v", err)
		_, err = Parse(validArchive, "not-hex")
		testassert.True(t, errors.Is(err, ErrDigestMismatch), "got %v", err)
	})

	t.Run("schema not 1", func(t *testing.T) {
		for _, schema := range []int{0, 2, -1} {
			m := sampleManifest()
			m.Schema = schema
			m.Files = map[string]string{"KANDER-AGENTS.md": SHA256Hex([]byte("# a\n"))}
			archive, sha := buildRawTarGz(t, []rawTarEntry{
				{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: mustMarshalManifest(t, m)},
				{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: "rules/KANDER-AGENTS.md"}, body: []byte("# a\n")},
			})
			_, err := Parse(archive, sha)
			testassert.True(t, errors.Is(err, ErrInvalidPackage), "schema %d: got %v", schema, err)
			testassert.True(t, errors.Is(err, ErrUnsupportedSchema), "schema %d: got %v", schema, err)
		}
		futureBody := []byte(`{"schema":2,"rules_version":"2.2.0","revision":1,"min_kander_version":"2.2.0","created_at":"2026-12-31T12:00:00Z","files":["future"]}`)
		archive, sha := buildRawTarGz(t, []rawTarEntry{
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: futureBody},
		})
		_, err := Parse(archive, sha)
		testassert.True(t, errors.Is(err, ErrInvalidPackage), "future schema: got %v", err)
		testassert.True(t, errors.Is(err, ErrUnsupportedSchema), "future schema: got %v", err)
	})

	t.Run("file hash mismatch", func(t *testing.T) {
		m := sampleManifest()
		m.Files = map[string]string{"KANDER-AGENTS.md": SHA256Hex([]byte("# expected\n"))}
		archive, sha := buildRawTarGz(t, []rawTarEntry{
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: mustMarshalManifest(t, m)},
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: "rules/KANDER-AGENTS.md"}, body: []byte("# tampered\n")},
		})
		_, err := Parse(archive, sha)
		testassert.True(t, errors.Is(err, ErrInvalidPackage), "got %v", err)
	})

	t.Run("manifest missing file present in archive", func(t *testing.T) {
		m := sampleManifest()
		m.Files = map[string]string{"KANDER-AGENTS.md": SHA256Hex([]byte("# a\n"))}
		archive, sha := buildRawTarGz(t, []rawTarEntry{
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: mustMarshalManifest(t, m)},
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: "rules/KANDER-AGENTS.md"}, body: []byte("# a\n")},
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: "rules/EXTRA.md"}, body: []byte("# b\n")},
		})
		_, err := Parse(archive, sha)
		testassert.True(t, errors.Is(err, ErrInvalidPackage), "got %v", err)
	})

	t.Run("manifest lists extra file absent from archive", func(t *testing.T) {
		m := sampleManifest()
		m.Files = map[string]string{
			"KANDER-AGENTS.md": SHA256Hex([]byte("# a\n")),
			"MISSING.md":       SHA256Hex([]byte("# b\n")),
		}
		archive, sha := buildRawTarGz(t, []rawTarEntry{
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: mustMarshalManifest(t, m)},
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: "rules/KANDER-AGENTS.md"}, body: []byte("# a\n")},
		})
		_, err := Parse(archive, sha)
		testassert.True(t, errors.Is(err, ErrInvalidPackage), "got %v", err)
	})

	t.Run("manifest not first entry", func(t *testing.T) {
		m := sampleManifest()
		m.Files = map[string]string{"KANDER-AGENTS.md": SHA256Hex([]byte("# a\n"))}
		archive, sha := buildRawTarGz(t, []rawTarEntry{
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: "rules/KANDER-AGENTS.md"}, body: []byte("# a\n")},
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: mustMarshalManifest(t, m)},
		})
		_, err := Parse(archive, sha)
		testassert.True(t, errors.Is(err, ErrInvalidPackage), "got %v", err)
	})

	t.Run("invalid filenames", func(t *testing.T) {
		badNames := []string{
			"/abs.md",
			"../escape.md",
			"a/../b.md",
			`sub\file.md`,
			"notes.txt",
			"C:drive.md",
			"a//b.md",
			"./dot.md",
		}
		testassert.Err(t, ValidateRuleName(""))
		for _, bad := range badNames {
			m := sampleManifest()
			body := []byte("# bad\n")
			m.Files = map[string]string{bad: SHA256Hex(body)}
			archive, sha := buildRawTarGz(t, []rawTarEntry{
				{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: mustMarshalManifest(t, m)},
				{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: RulesPrefix + bad}, body: body},
			})
			_, err := Parse(archive, sha)
			testassert.True(t, errors.Is(err, ErrInvalidPackage), "bad name %q: got %v", bad, err)
		}
		mEmpty := sampleManifest()
		mEmpty.Files = map[string]string{"": SHA256Hex([]byte("# bad\n"))}
		archiveEmpty, shaEmpty := buildRawTarGz(t, []rawTarEntry{
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: mustMarshalManifest(t, mEmpty)},
		})
		_, errEmpty := Parse(archiveEmpty, shaEmpty)
		testassert.True(t, errors.Is(errEmpty, ErrInvalidPackage), "empty name in manifest: got %v", errEmpty)
		m := sampleManifest()
		body := []byte("# outside\n")
		m.Files = map[string]string{"KANDER-AGENTS.md": SHA256Hex(body)}
		archive, sha := buildRawTarGz(t, []rawTarEntry{
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: mustMarshalManifest(t, m)},
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: "/etc/KANDER-AGENTS.md"}, body: body},
		})
		_, err := Parse(archive, sha)
		testassert.True(t, errors.Is(err, ErrInvalidPackage), "absolute tar path: got %v", err)
	})

	t.Run("non-regular entries", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			hdr  tar.Header
		}{
			{"directory", tar.Header{Typeflag: tar.TypeDir, Name: "rules/", Mode: 0o755}},
			{"symlink", tar.Header{Typeflag: tar.TypeSymlink, Name: "rules/link.md", Linkname: "KANDER-AGENTS.md"}},
			{"hardlink", tar.Header{Typeflag: tar.TypeLink, Name: "rules/hard.md", Linkname: "rules/KANDER-AGENTS.md"}},
		} {
			m := sampleManifest()
			body := []byte("# a\n")
			m.Files = map[string]string{"KANDER-AGENTS.md": SHA256Hex(body)}
			hdr := tc.hdr
			archive, sha := buildRawTarGz(t, []rawTarEntry{
				{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: mustMarshalManifest(t, m)},
				{hdr: &hdr},
				{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: "rules/KANDER-AGENTS.md"}, body: body},
			})
			_, err := Parse(archive, sha)
			testassert.True(t, errors.Is(err, ErrInvalidPackage), "%s: got %v", tc.name, err)
		}
	})

	t.Run("archive size limit", func(t *testing.T) {
		oversized := make([]byte, MaxArchiveSize+1)
		_, err := Parse(oversized, SHA256Hex(oversized))
		testassert.True(t, errors.Is(err, ErrOversized), "got %v", err)
		_, err = Read(bytes.NewReader(oversized), SHA256Hex(oversized))
		testassert.True(t, errors.Is(err, ErrOversized), "read got %v", err)
	})

	t.Run("single file size limit", func(t *testing.T) {
		big := bytes.Repeat([]byte("a"), int(MaxFileSize)+1)
		m := sampleManifest()
		m.Files = map[string]string{"BIG.md": SHA256Hex(big)}
		archive, sha := buildRawTarGz(t, []rawTarEntry{
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName}, body: mustMarshalManifest(t, m)},
			{hdr: &tar.Header{Typeflag: tar.TypeReg, Name: "rules/BIG.md"}, body: big},
		})
		_, err := Parse(archive, sha)
		testassert.True(t, errors.Is(err, ErrOversized), "got %v", err)
	})

	t.Run("total unpacked size limit", func(t *testing.T) {
		chunk := bytes.Repeat([]byte("b"), int(MaxFileSize))
		chunkHash := SHA256Hex(chunk)
		m := sampleManifest()
		m.Files = map[string]string{}
		entries := make([]rawTarEntry, 0, 18)
		for i := range 17 {
			name := fmt.Sprintf("f%02d.md", i)
			m.Files[name] = chunkHash
		}
		entries = append(entries, rawTarEntry{
			hdr:  &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName},
			body: mustMarshalManifest(t, m),
		})
		for i := range 17 {
			entries = append(entries, rawTarEntry{
				hdr:  &tar.Header{Typeflag: tar.TypeReg, Name: fmt.Sprintf("rules/f%02d.md", i)},
				body: chunk,
			})
		}
		archive, sha := buildRawTarGz(t, entries)
		testassert.True(t, int64(len(archive)) <= MaxArchiveSize, "test fixture archive itself should fit within MaxArchiveSize")
		_, err := Parse(archive, sha)
		testassert.True(t, errors.Is(err, ErrOversized), "got %v", err)
	})

	t.Run("file count limit", func(t *testing.T) {
		body := []byte("x")
		hash := SHA256Hex(body)
		m := sampleManifest()
		m.Files = map[string]string{}
		entries := make([]rawTarEntry, 0, MaxFileCount+2)
		for i := range MaxFileCount + 1 {
			m.Files[fmt.Sprintf("f%04d.md", i)] = hash
		}
		entries = append(entries, rawTarEntry{
			hdr:  &tar.Header{Typeflag: tar.TypeReg, Name: ManifestEntryName},
			body: mustMarshalManifest(t, m),
		})
		for i := range MaxFileCount + 1 {
			entries = append(entries, rawTarEntry{
				hdr:  &tar.Header{Typeflag: tar.TypeReg, Name: fmt.Sprintf("rules/f%04d.md", i)},
				body: body,
			})
		}
		archive, sha := buildRawTarGz(t, entries)
		_, err := Parse(archive, sha)
		testassert.True(t, errors.Is(err, ErrOversized), "got %v", err)
	})

	t.Run("sanity valid still parses", func(t *testing.T) {
		_, err := Parse(validArchive, validSHA)
		testassert.NoErr(t, err)
	})
}

func TestApplicable(t *testing.T) {
	cases := []struct {
		name      string
		running   string
		rulesVer  string
		revision  int
		minKander string
		want      bool
	}{
		{"equal version r1", "2.1.0", "2.1.0", 1, "2.1.0", true},
		{"equal version r2", "2.1.0", "2.1.0", 2, "2.1.0", true},
		{"equal version rev 0 rejected", "2.1.0", "2.1.0", 0, "2.1.0", false},
		{"running lower than rules and meets min", "2.0.8", "2.1.0", 1, "2.0.8", true},
		{"running lower than rules and above min", "2.0.9", "2.1.0", 1, "2.0.8", true},
		{"running lower than min_kander_version", "2.0.8", "2.1.0", 1, "2.1.0", false},
		{"running higher than rules_version", "2.2.0", "2.1.0", 1, "2.1.0", false},
		{"prerelease equal r1", "2.1.0-beta.1", "2.1.0-beta.1", 1, "2.1.0-beta.1", true},
		{"prerelease running below stable rules meeting min", "2.1.0-beta.1", "2.1.0", 1, "2.1.0-beta.1", true},
		{"prerelease running below stable min", "2.1.0-beta.1", "2.1.0", 1, "2.1.0", false},
		{"stable running above prerelease rules", "2.1.0", "2.1.0-beta.1", 1, "2.1.0-beta.1", false},
		{"git describe suffix rejected", "2.1.0-3-g1234abc", "2.1.0", 1, "2.1.0", false},
		{"git describe on prerelease rejected", "2.1.0-beta.1-2-gabcdef0", "2.1.0", 1, "2.1.0-beta.1", false},
		{"dev rejected", "dev", "2.1.0", 1, "2.1.0", false},
		{"dev prerelease rejected", "2.1.0-dev+abc123", "2.1.0", 1, "2.1.0", false},
		{"empty running rejected", "", "2.1.0", 1, "2.1.0", false},
		{"unparseable running rejected", "custom-build", "2.1.0", 1, "2.1.0", false},
		{"negative revision rejected", "2.1.0", "2.1.0", -1, "2.1.0", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Applicable(tc.running, tc.rulesVer, tc.revision, tc.minKander)
			testassert.Eq(t, got, tc.want, "Applicable(%q, %q, %d, %q)", tc.running, tc.rulesVer, tc.revision, tc.minKander)
		})
	}
}

func TestCompareVersions(t *testing.T) {
	testassert.Eq(t, CompareVersions("2.1.0", 1, "2.1.0", 1), 0)
	testassert.Eq(t, CompareVersions("2.1.0", 1, "2.1.0", 2), -1)
	testassert.Eq(t, CompareVersions("2.1.0", 3, "2.1.0", 2), 1)
	testassert.Eq(t, CompareVersions("2.1.0", 9, "2.2.0", 1), -1)
	testassert.Eq(t, CompareVersions("2.1.0-beta.1", 2, "2.1.0", 1), -1)
}

func TestAssetNameRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		ver string
		rev int
		out string
	}{
		{"2.1.0", 1, "kander-rules-2.1.0-r1.tar.gz"},
		{"2.1.0-beta.1", 12, "kander-rules-2.1.0-beta.1-r12.tar.gz"},
		{"2.1.0-rc.2", 3, "kander-rules-2.1.0-rc.2-r3.tar.gz"},
	} {
		name, err := AssetName(tc.ver, tc.rev)
		testassert.NoErr(t, err)
		testassert.Eq(t, name, tc.out)
		gotVer, gotRev, ok := ParseAssetName(name)
		testassert.True(t, ok, "ParseAssetName(%q)", name)
		testassert.Eq(t, gotVer, tc.ver)
		testassert.Eq(t, gotRev, tc.rev)
	}

	for _, bad := range []string{
		"",
		"kander-rules-2.1.0.tar.gz",
		"kander-rules-2.1.0-r0.tar.gz",
		"kander-rules-2.1.0-r01.tar.gz",
		"kander-rules-v2.1.0-r1.tar.gz",
		"kander-rules-dev-r1.tar.gz",
		"kander-rules-2.1.0-rc.1.tar.gz",
		"../kander-rules-2.1.0-r1.tar.gz",
		"kander-rules-2.1.0-r1.zip",
	} {
		_, _, ok := ParseAssetName(bad)
		testassert.False(t, ok, "expected ParseAssetName(%q) to fail", bad)
	}
}

func TestActiveVersionFile(t *testing.T) {
	files := map[string]string{
		"KANDER-AGENTS.md": SHA256Hex([]byte("# entry\n")),
	}
	vf := VersionFile{
		Schema:           SchemaVersion,
		RulesVersion:     "2.1.0",
		Revision:         1,
		MinKanderVersion: "2.1.0",
		PackageSHA256:    SHA256Hex([]byte("archive")),
		Files:            files,
	}
	vfBytes, err := json.Marshal(vf)
	testassert.NoErr(t, err)
	stateBytes, err := json.Marshal(map[string]any{"kander_version": "2.1.0", "files": files})
	testassert.NoErr(t, err)

	got, ok := ActiveVersionFile("2.1.0", vfBytes, stateBytes)
	testassert.True(t, ok)
	testassert.Eq(t, got.DisplayVersion(), "2.1.0-r1")

	_, ok = ActiveVersionFile("dev", vfBytes, stateBytes)
	testassert.False(t, ok)
	_, ok = ActiveVersionFile("2.2.0", vfBytes, stateBytes)
	testassert.False(t, ok)
	_, ok = ActiveVersionFile("2.1.0", []byte("{invalid"), stateBytes)
	testassert.False(t, ok)

	mismatchState, err := json.Marshal(map[string]any{
		"files": map[string]string{"KANDER-AGENTS.md": SHA256Hex([]byte("# different\n"))},
	})
	testassert.NoErr(t, err)
	_, ok = ActiveVersionFile("2.1.0", vfBytes, mismatchState)
	testassert.False(t, ok)

	pendingState, err := json.Marshal(map[string]any{
		"files":   files,
		"pending": map[string]string{"KANDER-AGENTS.md": SHA256Hex([]byte("# next\n"))},
	})
	testassert.NoErr(t, err)
	_, ok = ActiveVersionFile("2.1.0", vfBytes, pendingState)
	testassert.False(t, ok)

	missingField := vf
	missingField.PackageSHA256 = ""
	missingBytes, err := json.Marshal(missingField)
	testassert.NoErr(t, err)
	_, ok = ActiveVersionFile("2.1.0", missingBytes, stateBytes)
	testassert.False(t, ok)
}
