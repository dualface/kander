package board

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"time"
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
	Manifest    ExportManifest
	TaskFiles   []ExportFile
	SharedFiles []ExportFile
	MetaFiles   []ExportFile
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
			if stateFilter[row.Summary.State] {
				taskIDs = append(taskIDs, row.Summary.TaskID)
				taskState[row.Summary.TaskID] = row.Summary.State
			}
		}
		slices.Sort(taskIDs)
		taskSet, groupSet := make(map[string]bool, len(taskIDs)), map[string]bool{}
		for _, id := range taskIDs {
			taskSet[id] = true
			docs, err := r.ListDocuments(id)
			if err != nil {
				return err
			}
			for _, docPath := range docs {
				if content, found, err := r.ReadDocument(id, docPath); err != nil {
					return err
				} else if found {
					if docPath == "spec.md" {
						if g := TaskGroupFrom(string(content)); g != "" {
							groupSet[g] = true
						}
					}
					attempt.TaskFiles = append(attempt.TaskFiles, ExportFile{Path: taskState[id] + "/" + id + "/" + docPath, Content: slices.Clone(content)})
				}
			}
		}
		if attempt.SharedFiles, err = collectExportShared(r, len(selectedStates) == len(States), taskSet, groupSet); err != nil {
			return err
		}
		if includeMeta {
			attempt.MetaFiles = collectExportMeta(r)
		}
		h := sha256.New()
		for _, list := range []*[]ExportFile{&attempt.TaskFiles, &attempt.SharedFiles, &attempt.MetaFiles} {
			slices.SortFunc(*list, func(a, b ExportFile) int { return cmp.Compare(a.Path, b.Path) })
			for _, f := range *list {
				fmt.Fprintf(h, "%s\x00%x\n", f.Path, sha256.Sum256(f.Content))
			}
		}
		attempt.Manifest = ExportManifest{
			SchemaVersion: ExportManifestSchemaVersion,
			GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
			States:        selectedStates,
			IncludeMeta:   includeMeta,
			TaskCount:     len(taskIDs),
			FileCount:     len(attempt.TaskFiles) + len(attempt.SharedFiles) + len(attempt.MetaFiles),
			Digest:        hex.EncodeToString(h.Sum(nil)),
		}
		out = attempt
		return nil
	})
	return out, err
}

func normalizeExportStates(states []string) ([]string, error) {
	if len(states) == 0 {
		return slices.Clone(States), nil
	}
	out, seen := make([]string, 0, len(states)), map[string]bool{}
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

func collectExportShared(r *ReadTx, allStates bool, taskSet, groupSet map[string]bool) ([]ExportFile, error) {
	groups, err := r.ListGroupIDs()
	if err != nil {
		return nil, err
	}
	records, fileData := map[ImportRecordKey][]ExportFile{}, map[string][]byte{}
	for _, g := range groups {
		docs, err := r.ListGroupDocuments(g, "")
		if err != nil {
			return nil, err
		}
		for _, p := range docs {
			rel := ".kander/groups/" + g + "/" + p
			if g == V1IssueResultsGroup {
				rel = ".kander/issue-results/v1/" + p
			}
			key := ImportRecord(rel)
			if key == (ImportRecordKey{}) || key.Kind == "runtime" || key.Kind == "operation" {
				continue
			}
			if data, found, err := r.ReadGroupDocument(g, p); err != nil {
				return nil, err
			} else if found {
				cloned := slices.Clone(data)
				records[key] = append(records[key], ExportFile{Path: rel, Content: cloned})
				fileData[rel] = cloned
			}
		}
	}
	var out []ExportFile
	for key, files := range records {
		if allStates || exportRecordSelected(key, files, fileData, taskSet, groupSet) {
			out = append(out, files...)
		}
	}
	return out, nil
}

func exportRecordSelected(key ImportRecordKey, files []ExportFile, fileData map[string][]byte, taskSet, groupSet map[string]bool) bool {
	if key.Kind == "execution" || key.Kind == "prune" || key.Kind == "review-task" {
		return taskSet[key.ID]
	}
	if key.Kind == "group" {
		return groupSet[key.ID]
	}
	rels := make([]string, len(files))
	for i, f := range files {
		rels[i] = f.Path
	}
	owners, err := v1OwnersForKey(key, rels, fileData, nil, nil)
	return err == nil && slices.ContainsFunc(owners, func(id string) bool { return taskSet[id] })
}

func collectExportMeta(r *ReadTx) []ExportFile {
	var files []ExportFile
	addJSON := func(path string, v any) {
		if data, err := json.MarshalIndent(v, "", "  "); err == nil {
			files = append(files, ExportFile{Path: path, Content: append(data, '\n')})
		}
	}
	if act, found, err := r.GetResidualActivation(); err == nil && found {
		addJSON("meta/residual-activation.json", act)
	}
	if pol, found, err := r.GetPolicy(); err == nil && found {
		addJSON("meta/policy.json", pol)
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
	return files
}
