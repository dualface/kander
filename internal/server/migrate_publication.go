package server

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/importpublication"
)

// importPublication is control/import-pending.json. StagedDigest is the digest
// of the full staged board. Schema 1 stored EmptyDigest instead of TargetDigest
// and may omit StagedDigest if the staged board equals the source snapshot.
type importPublication struct {
	Schema       int          `json:"schema"`
	Record       importRecord `json:"record"`
	EmptyDigest  string       `json:"empty_digest,omitempty"`
	TargetDigest string       `json:"target_digest,omitempty"`
	StagedDigest string       `json:"staged_digest,omitempty"`
	EventSource  string       `json:"event_source,omitempty"`
	EventHop     int          `json:"event_hop,omitzero"`
	EventActor   string       `json:"event_actor,omitempty"`
	EventAt      time.Time    `json:"event_at,omitzero"`
}

func (p importPublication) targetDigest() string {
	if p.Schema == 1 {
		return p.EmptyDigest
	}
	return p.TargetDigest
}

func validImportDigest(value string) bool {
	_, err := hex.DecodeString(value)
	return len(value) == 64 && strings.ToLower(value) == value && err == nil
}

func (p *project) readImportRecord(snapshot string) (importRecord, error) {
	var record importRecord
	found, err := readJSON(p.root, importRecordPath(snapshot), &record)
	if err != nil {
		return importRecord{}, err
	}
	if found {
		if record.Snapshot != snapshot {
			return importRecord{}, errors.New("import record does not match its snapshot")
		}
		return record, nil
	}
	found, err = readJSON(p.root, filepath.Join("control", "import.json"), &record)
	if !found || record.Snapshot != snapshot {
		return importRecord{}, err
	}
	return record, err
}

func importRecordPath(snapshot string) string {
	return filepath.Join("control", "imports", snapshot+".json")
}

func (p importPublication) stagedDigest() string {
	if p.StagedDigest != "" {
		return p.StagedDigest
	}
	return p.Record.Snapshot
}

func (s *Server) importCheckpoint(step string) error {
	if s.importFault != nil {
		return s.importFault(step)
	}
	return nil
}
func importPathsOverlap(first, second string) bool {
	contains := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return contains(first, second) || contains(second, first)
}
func importDirectoryExists(root, path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || fs.IsReparsePoint(path) || fs.IsReparsePoint(root) {
		return false, errors.New("import publication directory is not a regular private directory")
	}
	return true, nil
}
func removeImportDirectory(root, path string) error {
	found, err := importDirectoryExists(root, path)
	if err != nil || !found {
		return err
	}
	return os.RemoveAll(path)
}
func removeImportValidationFiles(staging string, original []string, expected string) error {
	files, _, err := snapshotTree(staging)
	if err != nil {
		return err
	}
	retained := make(map[string]bool, len(original))
	for _, rel := range original {
		retained[rel] = true
	}
	for _, rel := range files {
		if retained[rel] {
			continue
		}
		if !strings.HasPrefix(rel, ".kander/locks/") || !strings.HasSuffix(rel, ".lock") {
			return errors.New("import validation unexpectedly created a data file")
		}
		path := filepath.Join(staging, filepath.FromSlash(rel))
		data, err := fs.ReadRegularFile(staging, path)
		if err != nil {
			return err
		}
		if len(data) != 0 {
			return errors.New("import validation changed a lock file")
		}
		if _, err := fs.RemoveRegularFileIfExists(staging, path); err != nil {
			return err
		}
	}
	_, digest, err := snapshotTree(staging)
	if err != nil {
		return err
	}
	// The caller compares this exact tree again against the durable intent.
	if digest != expected {
		return errors.New("import validation changed staged evidence")
	}
	return nil
}

// recoverImport finishes a publication whose intent is durable. Without an
// intent, a board.import left by a failed or interrupted import can never be
// published, so it is removed.
func (p *project) recoverImport() error {
	var pending importPublication
	found, err := readJSON(p.root, filepath.Join("control", "import-pending.json"), &pending)
	if err != nil {
		return err
	}
	if !found {
		stageExists, err := importDirectoryExists(p.root, filepath.Join(p.root, "board.import"))
		if err != nil {
			p.log().Error("remove board import staging", "error", err)
			return nil
		}
		proj := importPubProjection{intentPresent: false}
		if stageExists {
			proj.staging = importpublication.StagingStatePartial
		}
		return p.executeImportPublication(importPublication{}, proj)
	}
	if err := p.publishImport(pending); err != nil {
		return err
	}
	p.importPublished()
	return nil
}

// discardImportStaging removes board.import when no publication intent
// refers to it. A failed removal is logged only: the next import removes the
// directory again before it stages a new copy.
func (p *project) discardImportStaging() {
	if err := removeImportDirectory(p.root, filepath.Join(p.root, "board.import")); err != nil {
		p.log().Error("remove board import staging", "error", err)
	}
}

func (p *project) publishImport(pending importPublication) error {
	proj, err := p.observeImportPublication(pending)
	if err != nil {
		return err
	}
	return p.executeImportPublication(pending, proj)
}
