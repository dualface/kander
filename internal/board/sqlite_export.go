package board

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
)

const ExportManifestSchemaVersion = 1

type ExportFile struct {
	Path    string
	Content []byte
}

type ExportManifest struct {
	SchemaVersion int      `json:"schema_version"`
	GeneratedAt   string   `json:"generated_at"`
	States        []string `json:"states"`
	IncludeMeta   bool     `json:"include_meta"`
	TaskCount     int      `json:"task_count"`
	FileCount     int      `json:"file_count"`
	Digest        string   `json:"digest"`
}

type BoardExportSnapshot struct {
	Manifest  ExportManifest
	TaskFiles []ExportFile
	MetaFiles []ExportFile
}

func ExportSnapshot(dbPath string, states []string, includeMeta bool) (BoardExportSnapshot, error) {
	return ExportSnapshotContext(context.Background(), dbPath, states, includeMeta)
}

func ExportSnapshotContext(ctx context.Context, dbPath string, states []string, includeMeta bool) (BoardExportSnapshot, error) {
	selectedStates, err := normalizeExportStates(states)
	if err != nil {
		return BoardExportSnapshot{}, err
	}
	stateFilter := make(map[string]bool, len(selectedStates))
	for _, st := range selectedStates {
		stateFilter[st] = true
	}

	var out BoardExportSnapshot
	err = WithReadOnlySnapshotContext(ctx, dbPath, func(r *ReadTx) error {
		var attempt BoardExportSnapshot
		rows, _, err := r.ListTasks(TaskListQuery{}, nil)
		if err != nil {
			return err
		}
		var taskIDs []string
		taskState := map[string]string{}
		for _, row := range rows {
			if !stateFilter[row.Summary.State] {
				continue
			}
			taskIDs = append(taskIDs, row.Summary.TaskID)
			taskState[row.Summary.TaskID] = row.Summary.State
		}
		slices.Sort(taskIDs)

		for _, id := range taskIDs {
			docs, err := r.ListDocuments(id)
			if err != nil {
				return err
			}
			for _, docPath := range docs {
				content, found, err := r.ReadDocument(id, docPath)
				if err != nil {
					return err
				}
				if !found {
					continue
				}
				attempt.TaskFiles = append(attempt.TaskFiles, ExportFile{
					Path:    taskState[id] + "/" + id + "/" + docPath,
					Content: slices.Clone(content),
				})
			}
		}

		if includeMeta {
			metaFiles, err := collectExportMeta(r)
			if err != nil {
				return err
			}
			attempt.MetaFiles = metaFiles
		}

		slices.SortFunc(attempt.TaskFiles, func(a, b ExportFile) int {
			return cmp.Compare(a.Path, b.Path)
		})
		slices.SortFunc(attempt.MetaFiles, func(a, b ExportFile) int {
			return cmp.Compare(a.Path, b.Path)
		})

		h := sha256.New()
		for _, f := range attempt.TaskFiles {
			sum := sha256.Sum256(f.Content)
			fmt.Fprintf(h, "%s\x00%x\n", f.Path, sum)
		}
		for _, f := range attempt.MetaFiles {
			sum := sha256.Sum256(f.Content)
			fmt.Fprintf(h, "%s\x00%x\n", f.Path, sum)
		}
		attempt.Manifest = ExportManifest{
			SchemaVersion: ExportManifestSchemaVersion,
			GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
			States:        selectedStates,
			IncludeMeta:   includeMeta,
			TaskCount:     len(taskIDs),
			FileCount:     len(attempt.TaskFiles) + len(attempt.MetaFiles),
			Digest:        hex.EncodeToString(h.Sum(nil)),
		}
		out = attempt
		return nil
	})
	if err != nil {
		return BoardExportSnapshot{}, err
	}
	return out, nil
}

func normalizeExportStates(states []string) ([]string, error) {
	if len(states) == 0 {
		return slices.Clone(States), nil
	}
	out := make([]string, 0, len(states))
	seen := map[string]bool{}
	for _, st := range states {
		if _, ok := stateSet[st]; !ok {
			return nil, kanbanError("board.unknown_state", st)
		}
		if !seen[st] {
			seen[st] = true
			out = append(out, st)
		}
	}
	return out, nil
}

func collectExportMeta(r *ReadTx) ([]ExportFile, error) {
	var files []ExportFile
	if act, found, err := r.GetResidualActivation(); err == nil && found {
		if data, err := json.MarshalIndent(act, "", "  "); err == nil {
			files = append(files, ExportFile{Path: "meta/residual-activation.json", Content: append(data, '\n')})
		}
	}
	if pol, found, err := r.GetPolicy(); err == nil && found {
		if data, err := json.MarshalIndent(pol, "", "  "); err == nil {
			files = append(files, ExportFile{Path: "meta/policy.json", Content: append(data, '\n')})
		}
	}
	if claims, err := r.ListClaims(); err == nil {
		for _, c := range claims {
			files = append(files, ExportFile{Path: "meta/claims/" + c.TaskID + ".json", Content: slices.Clone(c.Payload)})
		}
	}
	if gclaims, err := r.ListGroupClaims(); err == nil {
		for _, gc := range gclaims {
			files = append(files, ExportFile{Path: "meta/group-claims/" + gc.GroupID + ".json", Content: slices.Clone(gc.Payload)})
		}
	}
	if orders, err := r.ListStartOrders("", ""); err == nil {
		for _, o := range orders {
			files = append(files, ExportFile{Path: "meta/start-orders/" + o.OrderID + ".json", Content: slices.Clone(o.Payload)})
		}
	}
	groups, err := r.ListGroupIDs()
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		docs, err := r.ListGroupDocuments(g, "")
		if err != nil {
			return nil, err
		}
		for _, p := range docs {
			data, found, err := r.ReadGroupDocument(g, p)
			if err != nil {
				return nil, err
			}
			if !found {
				continue
			}
			files = append(files, ExportFile{
				Path:    "meta/groups/" + g + "/" + p,
				Content: slices.Clone(data),
			})
		}
	}
	return files, nil
}

func WriteExportSnapshot(targetDir string, snap BoardExportSnapshot) error {
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absDir, 0o700); err != nil {
		return err
	}
	writeFiles := func(files []ExportFile) error {
		for _, f := range files {
			dst := filepath.Join(absDir, filepath.FromSlash(f.Path))
			if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
				return err
			}
			if err := fs.WriteBytesAtomicInherited(absDir, dst, f.Content, true); err != nil {
				return err
			}
		}
		return nil
	}
	if err := writeFiles(snap.TaskFiles); err != nil {
		return err
	}
	if err := writeFiles(snap.MetaFiles); err != nil {
		return err
	}
	manifestBytes, err := json.MarshalIndent(snap.Manifest, "", "  ")
	if err != nil {
		return err
	}
	return fs.WriteBytesAtomicInherited(absDir, filepath.Join(absDir, "export-manifest.json"), append(manifestBytes, '\n'), true)
}
