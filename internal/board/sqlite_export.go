package board

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

const ExportManifestSchemaVersion = 1

type ExportFile struct {
	Path    string
	Content []byte
}

type ExportManifest struct {
	SchemaVersion int               `json:"schema_version"`
	GeneratedAt   string            `json:"generated_at"`
	States        []string          `json:"states"`
	IncludeMeta   bool              `json:"include_meta"`
	TaskCount     int               `json:"task_count"`
	FileCount     int               `json:"file_count"`
	Digest        string            `json:"digest"`
	Files         map[string]string `json:"files,omitempty"`
}

type BoardExportSnapshot struct {
	Manifest                          ExportManifest
	TaskFiles, SharedFiles, MetaFiles []ExportFile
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
		taskState, taskSet, groupSet := map[string]string{}, map[string]bool{}, map[string]bool{}
		for _, row := range rows {
			if stateFilter[row.Summary.State] {
				id := row.Summary.TaskID
				taskIDs, taskState[id], taskSet[id] = append(taskIDs, id), row.Summary.State, true
			}
		}
		slices.Sort(taskIDs)
		for _, id := range taskIDs {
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
		h, manifestFiles := sha256.New(), map[string]string{}
		for _, list := range []*[]ExportFile{&attempt.TaskFiles, &attempt.SharedFiles, &attempt.MetaFiles} {
			slices.SortFunc(*list, func(a, b ExportFile) int { return cmp.Compare(a.Path, b.Path) })
			for _, f := range *list {
				sum := sha256.Sum256(f.Content)
				manifestFiles[f.Path] = hex.EncodeToString(sum[:])
				fmt.Fprintf(h, "%s\x00%x\n", f.Path, sum)
			}
		}
		attempt.Manifest = ExportManifest{
			SchemaVersion: ExportManifestSchemaVersion, GeneratedAt: time.Now().UTC().Format(time.RFC3339),
			States: selectedStates, IncludeMeta: includeMeta, TaskCount: len(taskIDs),
			FileCount: len(attempt.TaskFiles) + len(attempt.SharedFiles) + len(attempt.MetaFiles),
			Digest:    hex.EncodeToString(h.Sum(nil)), Files: manifestFiles,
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
			seen[st], out = true, append(out, st)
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
				records[key], fileData[rel] = append(records[key], ExportFile{Path: rel, Content: cloned}), cloned
			}
		}
	}
	selected := map[ImportRecordKey]bool{}
	for key, files := range records {
		if allStates || exportRecordSelected(key, files, fileData, taskSet, groupSet) {
			selected[key] = true
		}
	}
	if !allStates {
		expandExportReviewClosure(selected, records)
	}
	var out []ExportFile
	for key, files := range records {
		if selected[key] {
			out = append(out, files...)
		}
	}
	return out, nil
}

func expandExportReviewClosure(selected map[ImportRecordKey]bool, records map[ImportRecordKey][]ExportFile) {
	changed := false
	add := func(kind, id string) {
		if k := (ImportRecordKey{kind, id}); id != "" && !selected[k] && len(records[k]) > 0 {
			selected[k], changed = true, true
		}
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				switch t := val.(type) {
				case string:
					switch k {
					case "plan_id":
						add("review-plan", t)
					case "batch_id", "previous_batch_id", "covering_batch_id":
						add("review-batch", t)
					case "run_id", "previous_run_id", "replacement":
						add("review-run", t)
					}
				case []any:
					if k == "task_ids" || k == "skipped_members" {
						for _, elem := range t {
							if s, ok := elem.(string); ok {
								add("review-task", s)
								add("prune", s)
							}
						}
					} else {
						walk(t)
					}
				default:
					walk(val)
				}
			}
		case []any:
			for _, elem := range x {
				walk(elem)
			}
		}
	}
	for changed = true; changed; {
		changed = false
		for key := range selected {
			for _, f := range records[key] {
				var doc any
				if strings.HasSuffix(f.Path, ".json") && json.Unmarshal(f.Content, &doc) == nil {
					walk(doc)
				}
			}
		}
		for key, files := range records {
			if key.Kind != "review-run" || selected[key] {
				continue
			}
			for _, f := range files {
				var run struct {
					BatchID string `json:"batch_id"`
				}
				if isV1PrimaryRecord("review-run", f.Path) && json.Unmarshal(f.Content, &run) == nil && selected[ImportRecordKey{"review-batch", run.BatchID}] {
					add(key.Kind, key.ID)
				}
			}
		}
	}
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
