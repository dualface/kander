package board

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
)

type V1AtomicRemnant struct {
	Path, Target       string
	TargetExists, Same bool
}

type V1Card struct {
	TaskID, State, Spec, Group, OperationID   string
	LegacyFile, DefaultedSize, ContractFrozen bool
	SpecRawBytes                              int64
	Revision                                  uint64
	Documents                                 map[string][]byte
}

type V1DirectorySnapshot struct {
	Root, Digest  string
	FileCount     int
	TotalBytes    int64
	Cards         map[string]V1Card
	SharedFiles   map[string][]byte
	Records       map[ImportRecordKey][]string
	RecordOwners  map[ImportRecordKey][]string
	CardRefs      map[ImportRecordKey][]string
	Remnants      []V1AtomicRemnant
	DefaultedSize []string
}

func ReadV1Directory(ctx context.Context, root string, progress func(done, total int, bytes int64)) (V1DirectorySnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return V1DirectorySnapshot{}, err
	}
	if exists, err := fs.DirectoryExists(absRoot, absRoot); err != nil {
		return V1DirectorySnapshot{}, err
	} else if !exists {
		return V1DirectorySnapshot{}, kanbanError("board.board_directory_does_not_exist_or_is_a_symlink", absRoot)
	}
	var allFiles []string
	var walk func(rel string) error
	walk = func(rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := fs.ListDirectory(absRoot, filepath.Join(absRoot, rel))
		if err != nil {
			return err
		}
		for _, e := range entries {
			child := filepath.Join(rel, e.Name)
			slash := filepath.ToSlash(child)
			if isIgnoredExportArtifact(slash, e.Kind == fs.KindDirectory) {
				continue
			}
			switch e.Kind {
			case fs.KindDirectory:
				if err := walk(child); err != nil {
					return err
				}
			case fs.KindFile:
				allFiles = append(allFiles, slash)
			default:
				return kanbanError("board.task_path_must_not_contain_a_symlink_reparse_point", slash)
			}
		}
		return nil
	}
	if err := walk(""); err != nil {
		return V1DirectorySnapshot{}, err
	}
	slices.Sort(allFiles)

	out := V1DirectorySnapshot{
		Root: absRoot, Cards: map[string]V1Card{}, SharedFiles: map[string][]byte{},
		Records: map[ImportRecordKey][]string{}, RecordOwners: map[ImportRecordKey][]string{}, CardRefs: map[ImportRecordKey][]string{},
	}
	fileData := make(map[string][]byte, len(allFiles))
	fileSums := make(map[string][sha256.Size]byte, len(allFiles))
	remnantSums := make(map[string][sha256.Size]byte)
	digestHash := sha256.New()

	for i, rel := range allFiles {
		if err := ctx.Err(); err != nil {
			return V1DirectorySnapshot{}, err
		}
		if strings.HasPrefix(rel, ".kander/operations/pending/") {
			return V1DirectorySnapshot{}, kanbanError("board.transaction_pending", rel)
		}
		data, err := fs.ReadRegularFile(absRoot, filepath.Join(absRoot, filepath.FromSlash(rel)))
		if err != nil {
			return V1DirectorySnapshot{}, err
		}
		sum := sha256.Sum256(data)
		out.FileCount++
		out.TotalBytes += int64(len(data))
		fmt.Fprintf(digestHash, "%s\x00%x\n", rel, sum)
		if target, ok := ImportAtomicRemnant(rel); ok {
			out.Remnants = append(out.Remnants, V1AtomicRemnant{Path: rel, Target: target})
			remnantSums[rel] = sum
		} else {
			fileData[rel], fileSums[rel] = data, sum
		}
		if progress != nil {
			progress(i+1, len(allFiles), out.TotalBytes)
		}
	}
	for i := range out.Remnants {
		rem := &out.Remnants[i]
		if targetSum, ok := fileSums[rem.Target]; ok {
			rem.TargetExists, rem.Same = true, remnantSums[rem.Path] == targetSum
		}
	}
	out.Digest = hex.EncodeToString(digestHash.Sum(nil))

	groups := map[string][]string{}
	versions := map[string]versionRecord{}
	for _, rel := range allFiles {
		data, ok := fileData[rel]
		if !ok {
			continue
		}
		top, rest, hasSlash := strings.Cut(rel, "/")
		if strings.EqualFold(top, ".kander") {
			key := classifyLegacyBoardRecord(rel)
			if key == (ImportRecordKey{}) {
				return V1DirectorySnapshot{}, fmt.Errorf("unrecognized or unrecovered v1 board record %q", rel)
			}
			if key.Kind == "runtime" {
				continue
			}
			out.SharedFiles[rel] = data
			out.Records[key] = append(out.Records[key], rel)
			if key.Kind == "version" {
				var v versionRecord
				if err := json.Unmarshal(data, &v); err != nil {
					return V1DirectorySnapshot{}, fmt.Errorf("invalid version record %q: %w", rel, err)
				}
				versions[key.ID] = v
			}
			continue
		}
		if !hasSlash || !slices.Contains(States, top) {
			continue
		}
		state := top
		name, subPath, inDir := strings.Cut(rest, "/")
		if !inDir {
			id, ok := strings.CutSuffix(name, ".md")
			if !ok || !taskIDRe.MatchString(id) {
				continue
			}
			if _, dup := out.Cards[id]; dup {
				return V1DirectorySnapshot{}, fmt.Errorf("duplicate v1 task card %q", id)
			}
			card, err := buildV1Card(id, state, true, data)
			if err != nil {
				return V1DirectorySnapshot{}, err
			}
			out.Cards[id] = card
			if card.DefaultedSize {
				out.DefaultedSize = append(out.DefaultedSize, id)
			}
			if card.Group != "" {
				groups[card.Group] = append(groups[card.Group], id)
			}
			continue
		}
		id := name
		if !taskIDRe.MatchString(id) {
			continue
		}
		card, exists := out.Cards[id]
		if !exists {
			card = V1Card{TaskID: id, State: state, Documents: map[string][]byte{}}
		} else if card.State != state || card.LegacyFile {
			return V1DirectorySnapshot{}, fmt.Errorf("duplicate v1 task card %q across states or forms", id)
		}
		if subPath == "spec.md" {
			built, err := buildV1Card(id, state, false, data)
			if err != nil {
				return V1DirectorySnapshot{}, err
			}
			built.Documents = card.Documents
			built.Documents["spec.md"] = []byte(built.Spec)
			card = built
			if card.Group != "" {
				groups[card.Group] = append(groups[card.Group], id)
			}
		} else {
			if err := validStoreImportDocumentPath(subPath); err != nil {
				return V1DirectorySnapshot{}, err
			}
			card.Documents[subPath] = data
			if refKey := ImportCardRecordReference(subPath); refKey != (ImportRecordKey{}) {
				out.CardRefs[refKey] = append(out.CardRefs[refKey], id)
			}
		}
		out.Cards[id] = card
	}

	for id, card := range out.Cards {
		if _, hasSpec := card.Documents["spec.md"]; !hasSpec {
			return V1DirectorySnapshot{}, fmt.Errorf("v1 directory card %q (%s) is missing spec.md", id, filepath.Join(absRoot, card.State, id))
		}
		if card.DefaultedSize {
			out.DefaultedSize = append(out.DefaultedSize, id)
		}
		if v, ok := versions[id]; ok {
			card.Revision, card.OperationID, card.ContractFrozen = v.Revision, v.OperationID, v.ContractFrozen
		} else {
			card.Revision = 1
		}
		if IsLegacyGroupCard(card.Spec) {
			taskPlanRaw := out.SharedFiles[".kander/groups/"+reviewControlGroup+"/task-plans/"+id+".json"]
			addLegacyReviewRefs(card, taskPlanRaw, out.CardRefs)
		}
		out.Cards[id] = card
	}
	slices.Sort(out.DefaultedSize)
	for g := range groups {
		slices.Sort(groups[g])
		groups[g] = slices.Compact(groups[g])
	}
	owners, err := resolveV1RecordOwners(out.Records, fileData, groups, out.CardRefs)
	if err != nil {
		return V1DirectorySnapshot{}, err
	}
	out.RecordOwners = owners
	return out, nil
}

func isIgnoredExportArtifact(slash string, isDir bool) bool {
	return (slash == "export-manifest.json" && !isDir) || slash == "meta" || strings.HasPrefix(slash, "meta/")
}

func buildV1Card(id, state string, legacyFile bool, raw []byte) (V1Card, error) {
	if !utf8.Valid(raw) {
		return V1Card{}, kanbanError("board.task_document_is_not_valid_utf_8", id)
	}
	entry := Entry{TaskID: id, State: state, Kind: "large", Path: state + "/" + id, Document: state + "/" + id + "/spec.md"}
	if legacyFile {
		entry.Path, entry.Document, entry.Kind = state+"/"+id+".md", state+"/"+id+".md", "small"
	}
	group, defaulted := ImportCardDetails(entry, raw)
	spec, defaultedFlag := string(raw), false
	if defaulted != "" {
		spec, defaultedFlag = defaulted, true
	} else if legacyFile {
		normalized, _ := normalizeLegacyCard(spec)
		if len(fieldLines(normalized, FieldSize)) == 0 {
			spec, defaultedFlag = DefaultedSizeText(normalized), true
		} else {
			spec = normalized
		}
	}
	return V1Card{
		TaskID: id, State: state, LegacyFile: legacyFile, Spec: spec, SpecRawBytes: int64(len(raw)),
		DefaultedSize: defaultedFlag, Group: group, Documents: map[string][]byte{"spec.md": []byte(spec)},
	}, nil
}

func resolveV1RecordOwners(records map[ImportRecordKey][]string, fileData map[string][]byte, groups map[string][]string, refs map[ImportRecordKey][]string) (map[ImportRecordKey][]string, error) {
	out := make(map[ImportRecordKey][]string, len(records))
	for key, files := range records {
		if key.Kind == "operation" {
			continue
		}
		ids, err := v1OwnersForKey(key, files, fileData, groups, refs[key])
		if err != nil {
			return nil, err
		}
		out[key] = uniqueSortedIDs(ids)
	}
	for key, files := range records {
		if key.Kind != "operation" {
			continue
		}
		ids, err := v1OperationOwners(key, files[0], fileData, groups, out)
		if err != nil {
			return nil, err
		}
		out[key] = uniqueSortedIDs(ids)
	}
	return out, nil
}

func v1OwnersForKey(key ImportRecordKey, files []string, fileData map[string][]byte, groups map[string][]string, refs []string) ([]string, error) {
	invalid := func() error {
		return fmt.Errorf("cannot determine ownership of v1 board record %s %q", key.Kind, key.ID)
	}
	switch key.Kind {
	case "version", "execution", "review-task", "prune", "service-claim":
		return []string{key.ID}, nil
	case "service-group-claim":
		return slices.Clone(groups[key.ID]), nil
	case "group":
		ids := slices.Clone(groups[key.ID])
		for _, p := range files {
			var facts struct {
				TaskID  string                     `json:"task_id"`
				Members map[string]json.RawMessage `json:"members"`
			}
			if err := json.Unmarshal(fileData[p], &facts); err != nil {
				continue
			}
			ids = append(ids, slices.Collect(maps.Keys(facts.Members))...)
			if facts.TaskID != "" {
				ids = append(ids, facts.TaskID)
			}
		}
		return ids, nil
	case "issue-result":
		var store struct {
			TaskID  string `json:"task_id"`
			Records map[string]*struct {
				TaskIDs []string `json:"task_ids"`
			} `json:"records"`
		}
		if err := json.Unmarshal(fileData[files[0]], &store); err != nil || store.TaskID == "" {
			return nil, invalid()
		}
		ids := []string{store.TaskID}
		for _, item := range store.Records {
			if item != nil {
				ids = append(ids, item.TaskIDs...)
			}
		}
		return ids, nil
	case "service-start-order":
		var o struct {
			TaskID string `json:"task_id"`
		}
		if len(files) > 0 && json.Unmarshal(fileData[files[0]], &o) == nil && o.TaskID != "" {
			return []string{o.TaskID}, nil
		}
		return nil, nil
	case "residual":
		if id, ok := strings.CutSuffix(strings.TrimPrefix(key.ID, "cards/"), ".json"); ok && strings.HasPrefix(key.ID, "cards/") && taskIDRe.MatchString(id) {
			return []string{id}, nil
		}
		return nil, nil
	case "service-receipt", "service-outbox", "service-roster", "service-group":
		return nil, nil
	case "dispatch", "review-run", "review-batch", "review-plan":
		var metadata string
		for _, file := range files {
			if isV1PrimaryRecord(key.Kind, file) {
				metadata = file
				break
			}
		}
		if metadata == "" {
			if len(refs) > 0 || key.Kind == "dispatch" {
				return refs, nil
			}
			if key.Kind == "review-run" {
				if ids, ok := legacyReviewSidecarOwners(files, fileData, groups); ok {
					return ids, nil
				}
			}
			return nil, invalid()
		}
		var facts struct {
			TaskID  string   `json:"task_id"`
			TaskIDs []string `json:"task_ids"`
		}
		if json.Unmarshal(fileData[metadata], &facts) == nil {
			if key.Kind == "dispatch" && facts.TaskID != "" {
				return append(slices.Clone(refs), facts.TaskID), nil
			}
			if len(facts.TaskIDs) > 0 {
				return append(slices.Clone(refs), facts.TaskIDs...), nil
			}
		}
		if len(refs) > 0 || key.Kind == "dispatch" {
			return refs, nil
		}
	}
	return nil, invalid()
}

func v1OperationOwners(key ImportRecordKey, file string, fileData map[string][]byte, groups map[string][]string, owners map[ImportRecordKey][]string) ([]string, error) {
	var op struct {
		Phase     string            `json:"phase"`
		Revisions map[string]uint64 `json:"revisions"`
		Groups    []string          `json:"groups,omitempty"`
		Files     []struct {
			Path string `json:"path"`
		} `json:"files,omitempty"`
	}
	if err := json.Unmarshal(fileData[file], &op); err != nil || op.Phase != "committed" {
		return nil, fmt.Errorf("cannot determine ownership of v1 board record %s %q", key.Kind, key.ID)
	}
	ids := slices.Collect(maps.Keys(op.Revisions))
	for _, group := range op.Groups {
		ids = append(ids, groups[group]...)
	}
	for _, changed := range op.Files {
		ids = append(ids, owners[classifyLegacyBoardRecord(strings.ReplaceAll(changed.Path, "\\", "/"))]...)
	}
	return ids, nil
}

func isV1PrimaryRecord(kind, p string) bool {
	parts := strings.Split(p, "/")
	switch kind {
	case "dispatch":
		return true
	case "review-run":
		return (len(parts) == 6 && parts[5] == "run.json") || (len(parts) == 5 && parts[2] == pruneControlGroup && parts[3] == "compactions")
	case "review-batch":
		return len(parts) >= 4 && parts[3] == "batches"
	case "review-plan":
		return len(parts) >= 4 && parts[3] == "plans"
	}
	return false
}

func uniqueSortedIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

func legacyReviewRefsFromSpec(spec string) (runs, batches []string) {
	start, end, found, err := reviewSectionBounds(spec)
	if err != nil || !found {
		return nil, nil
	}
	for line := range strings.SplitSeq(spec[start:end], "\n") {
		line = strings.TrimSpace(line)
		raw, ok := strings.CutPrefix(line, "- ")
		if !ok {
			continue
		}
		var item struct {
			RunID   string `json:"run_id"`
			BatchID string `json:"batch_id"`
		}
		if json.Unmarshal([]byte(raw), &item) != nil {
			continue
		}
		if ValidReviewID(item.RunID) {
			runs = append(runs, item.RunID)
		}
		if ValidReviewID(item.BatchID) {
			batches = append(batches, item.BatchID)
		}
	}
	return runs, batches
}

func addLegacyReviewRefs(card V1Card, taskPlanRaw []byte, refs map[ImportRecordKey][]string) {
	runs, batches := legacyReviewRefsFromSpec(card.Spec)
	for _, runID := range runs {
		refs[ImportRecordKey{"review-run", runID}] = append(refs[ImportRecordKey{"review-run", runID}], card.TaskID)
	}
	for _, batchID := range batches {
		refs[ImportRecordKey{"review-batch", batchID}] = append(refs[ImportRecordKey{"review-batch", batchID}], card.TaskID)
	}
	for _, raw := range [][]byte{card.Documents["reviews/plan.json"], taskPlanRaw} {
		if len(raw) == 0 {
			continue
		}
		var plan struct {
			PlanID         string `json:"plan_id"`
			CurrentBatchID string `json:"current_batch_id"`
			Batches        []struct {
				BatchID string `json:"batch_id"`
			} `json:"batches"`
		}
		if json.Unmarshal(raw, &plan) != nil {
			continue
		}
		if ValidReviewID(plan.PlanID) {
			refs[ImportRecordKey{"review-plan", plan.PlanID}] = append(refs[ImportRecordKey{"review-plan", plan.PlanID}], card.TaskID)
		}
		if ValidReviewID(plan.CurrentBatchID) {
			refs[ImportRecordKey{"review-batch", plan.CurrentBatchID}] = append(refs[ImportRecordKey{"review-batch", plan.CurrentBatchID}], card.TaskID)
		}
		for _, b := range plan.Batches {
			if ValidReviewID(b.BatchID) {
				refs[ImportRecordKey{"review-batch", b.BatchID}] = append(refs[ImportRecordKey{"review-batch", b.BatchID}], card.TaskID)
			}
		}
	}
}

func legacyReviewSidecarOwners(files []string, fileData map[string][]byte, groups map[string][]string) ([]string, bool) {
	for _, file := range files {
		if !strings.HasSuffix(file, "/sidecar.json") {
			continue
		}
		var sidecar struct {
			TaskGroup string   `json:"task_group"`
			TaskIDs   []string `json:"task_ids"`
		}
		if json.Unmarshal(fileData[file], &sidecar) != nil || sidecar.TaskGroup == "" {
			continue
		}
		ids := slices.Clone(sidecar.TaskIDs)
		if len(ids) == 0 {
			ids = slices.Clone(groups[sidecar.TaskGroup])
		}
		return ids, true
	}
	return nil, false
}

func classifyLegacyBoardRecord(rel string) ImportRecordKey {
	if key := ImportRecord(rel); key != (ImportRecordKey{}) {
		return key
	}
	parts := strings.Split(rel, "/")
	if len(parts) < 4 || parts[0] != ".kander" || parts[1] != "groups" {
		return ImportRecordKey{}
	}
	group, path := parts[2], parts[3:]
	sub := strings.Join(path, "/")
	switch group {
	case ResidualControlGroup:
		if (len(path) == 1 && (path[0] == "seq.json" || path[0] == "index.json" || path[0] == "activation.json")) ||
			(len(path) == 2 && path[0] == "cards" && func() bool { _, ok := importJSONID(path[1:], taskIDRe.MatchString); return ok }()) {
			return ImportRecordKey{Kind: "residual", ID: sub}
		}
	case ServiceControlGroup:
		switch path[0] {
		case "claims":
			if id, ok := importJSONID(path[1:], taskIDRe.MatchString); ok {
				return ImportRecordKey{Kind: "service-claim", ID: id}
			}
		case "group-claims":
			if id, ok := importJSONID(path[1:], taskGroupRe.MatchString); ok {
				return ImportRecordKey{Kind: "service-group-claim", ID: id}
			}
		case "start-orders":
			if len(path) == 2 && importJSONFile(path[1]) {
				return ImportRecordKey{Kind: "service-start-order", ID: strings.TrimSuffix(path[1], ".json")}
			}
		case "receipts":
			if len(path) == 2 && importJSONFile(path[1]) {
				return ImportRecordKey{Kind: "service-receipt", ID: strings.TrimSuffix(path[1], ".json")}
			}
			if len(path) == 3 && path[1] == "live" && importJSONFile(path[2]) {
				return ImportRecordKey{Kind: "service-receipt", ID: "live/" + strings.TrimSuffix(path[2], ".json")}
			}
		case "outbox":
			if len(path) == 2 && importJSONFile(path[1]) {
				return ImportRecordKey{Kind: "service-outbox", ID: strings.TrimSuffix(path[1], ".json")}
			}
		case "publication-rosters", "integration-rosters":
			if validLegacyRosterPath(path) {
				return ImportRecordKey{Kind: "service-roster", ID: sub}
			}
		case "requests", "deliveries", "delivered", "delivery-history", "integrations", "task-integrations", "publications", "review-writers", "issue-results", "coordinator-leases":
			if validStoreDocumentPath(sub) == nil {
				return ImportRecordKey{Kind: "service-group", ID: sub}
			}
		}
	}
	return ImportRecordKey{}
}

func validLegacyRosterPath(parts []string) bool {
	if len(parts) < 3 || (parts[0] != "publication-rosters" && parts[0] != "integration-rosters") {
		return false
	}
	file := parts[len(parts)-1]
	if !importJSONFile(file) {
		return false
	}
	var subj []string
	if file == "head.json" {
		subj = parts[1 : len(parts)-1]
	} else if len(parts) >= 4 && parts[len(parts)-2] == "parts" {
		subj = parts[1 : len(parts)-2]
		if n, err := strconv.Atoi(strings.TrimSuffix(file, ".json")); err != nil || n < 0 {
			return false
		}
	} else {
		subj = parts[1 : len(parts)-1]
		if n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSuffix(file, ".json"), "part-")); err != nil || n < 0 {
			return false
		}
	}
	return len(subj) > 0 && !slices.ContainsFunc(subj, func(s string) bool { return s == "" || s == "." || s == ".." })
}
