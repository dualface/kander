package server

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
)

const (
	publicationRostersRoot = "publication-rosters"
	integrationRostersRoot = "integration-rosters"
	publicationRosterDepth = 3
	integrationRosterDepth = 5
)

// Quota bounds for staged roster uploads in one project. Package variables let
// tests exercise exact boundaries without exposing user-facing configuration.
var (
	maxRosterParts        uint64 = 64
	maxRosterProjectDirs         = 256
	maxRosterProjectBytes int64  = 64 << 20

	// Test hook allows refinement and negative-control tests to observe or wrap
	// rosterassembly transitions without duplicating shell logic.
	rosterStepFunc = rosterassembly.Step
)

func checkRosterPartCount(count uint64) error {
	if !rosterAllows(rosterassembly.Quota{
		PartsInBound: count <= maxRosterParts,
		DirsInBound:  true,
		BytesInBound: true,
	}) {
		return apiError(api.CodeQuotaExceeded, "staged roster exceeds maximum part count")
	}
	return nil
}

func stagedJSONSize(value any) (int64, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return 0, err
	}
	return int64(len(data)) + 1, nil
}

func readJSONWithSize(root, rel string, value any) (found bool, size int64, err error) {
	data, ok, err := fs.ReadRegularFileIfExists(root, filepath.Join(root, rel))
	if err != nil || !ok {
		return false, 0, err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return true, int64(len(data)), errors.Join(errors.New("control record "+rel+" is damaged"), err)
	}
	return true, int64(len(data)), nil
}

func statRegularFile(root, filePath string) (size int64, modTime time.Time, found bool, err error) {
	f, err := fs.OpenRegularFileIfExists(root, filePath)
	if err != nil || f == nil {
		return 0, time.Time{}, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, time.Time{}, false, err
	}
	if info.Size() < 0 {
		return 0, time.Time{}, false, errors.New("staged roster file has negative size")
	}
	return info.Size(), info.ModTime(), true, nil
}

func readRegularFileWithMeta(root, filePath string) (data []byte, size int64, modTime time.Time, found bool, err error) {
	f, err := fs.OpenRegularFileIfExists(root, filePath)
	if err != nil || f == nil {
		return nil, 0, time.Time{}, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, time.Time{}, false, err
	}
	if info.Size() < 0 {
		return nil, 0, time.Time{}, false, errors.New("staged roster file has negative size")
	}
	data, err = io.ReadAll(f)
	if err != nil {
		return nil, 0, time.Time{}, false, err
	}
	return data, int64(len(data)), info.ModTime(), true, nil
}

func parseRosterPartFileName(name string) (uint64, bool) {
	stem, ok := strings.CutSuffix(name, ".json")
	if !ok || stem == "" {
		return 0, false
	}
	n, err := strconv.ParseUint(stem, 10, 64)
	if err != nil || strconv.FormatUint(n, 10) != stem {
		return 0, false
	}
	return n, true
}

func validRosterPartFileName(name string) bool {
	_, ok := parseRosterPartFileName(name)
	return ok
}

// rosterAtomicRemnantTarget reuses board.ImportAtomicRemnant to recognize an
// interrupted atomic-write sibling temp file (".<target>.<pid>.<ns>.tmp")
// inside a staged roster directory.
func rosterAtomicRemnantTarget(relUnderService, filename string) (string, bool) {
	boardRel := path.Join(".kander", "groups", serviceGroup, relUnderService, filename)
	target, ok := board.ImportAtomicRemnant(boardRel)
	if !ok {
		return "", false
	}
	return path.Base(target), true
}

func isAllowedLeafRemnant(relUnderService, filename string, allowHead bool) bool {
	if !allowHead {
		return false
	}
	target, ok := rosterAtomicRemnantTarget(relUnderService, filename)
	return ok && target == "head.json"
}

func isAllowedPartRemnant(partsRelUnderService, filename string) bool {
	target, ok := rosterAtomicRemnantTarget(partsRelUnderService, filename)
	return ok && validRosterPartFileName(target)
}

func validPublicationLeafSegments(parts []string) bool {
	return len(parts) == publicationRosterDepth &&
		validRosterDigest(parts[0]) &&
		validRosterDigest(parts[1]) &&
		validRosterDigest(parts[2])
}

func validIntegrationLeafSegments(parts []string) bool {
	if len(parts) != integrationRosterDepth {
		return false
	}
	hash, ok := strings.CutPrefix(parts[0], "i-")
	if !ok || !validRosterDigest(hash) || !validRosterDigest(parts[1]) || !board.ValidTaskGroup(parts[2]) || !validRosterDigest(parts[3]) {
		return false
	}
	gen, err := strconv.ParseUint(parts[4], 10, 64)
	return err == nil && gen > 0 && strconv.FormatUint(gen, 10) == parts[4]
}

type rosterUsage struct {
	dirs         int
	bytes        int64
	targetExists bool
}

func rosterStagingUsage(root, targetRel string) (rosterUsage, error) {
	var usage rosterUsage
	targetSlash := filepath.ToSlash(targetRel)
	if err := walkRosterQuotaRoot(root, publicationRostersRoot, publicationRosterDepth, false, targetSlash, &usage); err != nil {
		return usage, err
	}
	if err := walkRosterQuotaRoot(root, integrationRostersRoot, integrationRosterDepth, true, targetSlash, &usage); err != nil {
		return usage, err
	}
	return usage, nil
}

func walkRosterQuotaRoot(root, base string, leafDepth int, allowHead bool, targetSlash string, usage *rosterUsage) error {
	basePath := filepath.Join(root, servicePath(base))
	exists, err := fs.DirectoryExists(root, basePath)
	if err != nil || !exists {
		return err
	}
	return walkRosterQuotaDir(root, basePath, base, nil, leafDepth, allowHead, targetSlash, usage)
}

func walkRosterQuotaDir(root, dirPath, relSlash string, segments []string, leafDepth int, allowHead bool, targetSlash string, usage *rosterUsage) error {
	entries, err := fs.ListDirectory(root, dirPath)
	if err != nil {
		return err
	}
	if len(segments) < leafDepth {
		for _, entry := range entries {
			if entry.Kind != fs.KindDirectory {
				return errors.New("unexpected entry in staged roster directory: " + relSlash + "/" + entry.Name)
			}
			childPath := filepath.Join(dirPath, entry.Name)
			childRel := relSlash + "/" + entry.Name
			childSegs := append(slices.Clip(segments), entry.Name)
			if err := walkRosterQuotaDir(root, childPath, childRel, childSegs, leafDepth, allowHead, targetSlash, usage); err != nil {
				return err
			}
		}
		return nil
	}
	if allowHead {
		if !validIntegrationLeafSegments(segments) {
			return errors.New("unexpected integration roster directory: " + relSlash)
		}
	} else {
		if !validPublicationLeafSegments(segments) {
			return errors.New("unexpected publication roster directory: " + relSlash)
		}
	}
	usage.dirs++
	if relSlash == targetSlash {
		usage.targetExists = true
	}
	for _, entry := range entries {
		childPath := filepath.Join(dirPath, entry.Name)
		switch {
		case allowHead && entry.Kind == fs.KindFile && (entry.Name == "head.json" || isAllowedLeafRemnant(relSlash, entry.Name, true)):
			size, _, found, err := statRegularFile(root, childPath)
			if err != nil {
				return err
			}
			if found {
				if err := addUsageBytes(&usage.bytes, size); err != nil {
					return err
				}
			}
		case entry.Kind == fs.KindDirectory && entry.Name == "parts":
			parts, err := fs.ListDirectory(root, childPath)
			if err != nil {
				return err
			}
			partsRel := relSlash + "/parts"
			for _, part := range parts {
				if part.Kind != fs.KindFile || (!validRosterPartFileName(part.Name) && !isAllowedPartRemnant(partsRel, part.Name)) {
					return errors.New("unexpected entry in staged roster parts directory: " + partsRel + "/" + part.Name)
				}
				size, _, found, err := statRegularFile(root, filepath.Join(childPath, part.Name))
				if err != nil {
					return err
				}
				if found {
					if err := addUsageBytes(&usage.bytes, size); err != nil {
						return err
					}
				}
			}
		default:
			return errors.New("unexpected entry in staged roster leaf directory: " + relSlash + "/" + entry.Name)
		}
	}
	return nil
}

func addUsageBytes(total *int64, delta int64) error {
	if delta < 0 || *total > math.MaxInt64-delta {
		return errors.New("staged roster size overflow")
	}
	*total += delta
	return nil
}

func (p *project) checkRosterProjectQuota(dir string, count uint64, addedBytes, replacedBytes int64) error {
	usage, err := rosterStagingUsage(p.root, dir)
	if err != nil {
		return err
	}
	nextDirs := usage.dirs
	if !usage.targetExists {
		nextDirs++
	}
	baseBytes := max(int64(0), usage.bytes-replacedBytes)
	bytesInBound := maxRosterProjectBytes >= 0 && addedBytes >= 0 &&
		addedBytes <= maxRosterProjectBytes &&
		baseBytes <= maxRosterProjectBytes-addedBytes
	if !rosterAllows(rosterassembly.Quota{
		PartsInBound: count <= maxRosterParts,
		DirsInBound:  nextDirs <= maxRosterProjectDirs,
		BytesInBound: bytesInBound,
	}) {
		return apiError(api.CodeQuotaExceeded, "project staged roster quota exceeded")
	}
	return nil
}
