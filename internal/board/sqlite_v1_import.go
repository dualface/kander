package board

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
)

type V1AtomicRemnant struct {
	Path         string
	Target       string
	TargetExists bool
	Same         bool
}

type V1Card struct {
	TaskID         string
	State          string
	LegacyFile     bool
	Spec           string
	DefaultedSize  bool
	Group          string
	Revision       uint64
	OperationID    string
	ContractFrozen bool
	Documents      map[string][]byte
}

type V1DirectorySnapshot struct {
	Root          string
	Digest        string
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

type V1ImportResult struct {
	AddedTasks       int
	ExistingTasks    []string
	SkippedConflicts []string
	ImportedFiles    int
}

func ReadV1Directory(ctx context.Context, root string, progress func(done, total int, bytes int64)) (V1DirectorySnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return V1DirectorySnapshot{}, err
	}
	exists, err := fs.DirectoryExists(absRoot, absRoot)
	if err != nil {
		return V1DirectorySnapshot{}, err
	}
	if !exists {
		return V1DirectorySnapshot{}, kanbanError("board.invalid_board_path", root)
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
		Root:         absRoot,
		Cards:        map[string]V1Card{},
		SharedFiles:  map[string][]byte{},
		Records:      map[ImportRecordKey][]string{},
		RecordOwners: map[ImportRecordKey][]string{},
		CardRefs:     map[ImportRecordKey][]string{},
	}

	fileData := make(map[string][]byte, len(allFiles))
	fileSums := make(map[string][sha256.Size]byte, len(allFiles))
	digestHash := sha256.New()

	remnantSums := make(map[string][sha256.Size]byte)
	for i, rel := range allFiles {
		if err := ctx.Err(); err != nil {
			return V1DirectorySnapshot{}, err
		}
		if isPendingOperationPath(rel) {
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
			if progress != nil {
				progress(i+1, len(allFiles), out.TotalBytes)
			}
			continue
		}
		fileData[rel] = data
		fileSums[rel] = sum
		if progress != nil {
			progress(i+1, len(allFiles), out.TotalBytes)
		}
	}
	for i := range out.Remnants {
		rem := &out.Remnants[i]
		if targetSum, ok := fileSums[rem.Target]; ok {
			rem.TargetExists = true
			rem.Same = remnantSums[rem.Path] == targetSum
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
			key := ImportRecord(rel)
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
			if strings.HasSuffix(name, ".md") {
				id := strings.TrimSuffix(name, ".md")
				if !taskIDRe.MatchString(id) {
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
			}
			continue
		}
		id := name
		if !taskIDRe.MatchString(id) {
			continue
		}
		card, exists := out.Cards[id]
		if !exists {
			card = V1Card{
				TaskID:    id,
				State:     state,
				Documents: map[string][]byte{},
			}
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
			if card.DefaultedSize {
				out.DefaultedSize = append(out.DefaultedSize, id)
			}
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
		if v, ok := versions[id]; ok {
			card.Revision = v.Revision
			card.OperationID = v.OperationID
			card.ContractFrozen = v.ContractFrozen
		} else {
			card.Revision = 1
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
	if slash == "export-manifest.json" && !isDir {
		return true
	}
	if slash == "meta" || strings.HasPrefix(slash, "meta/") {
		return true
	}
	return false
}

func isPendingOperationPath(rel string) bool {
	return strings.HasPrefix(rel, ".kander/operations/pending/")
}

func buildV1Card(id, state string, legacyFile bool, raw []byte) (V1Card, error) {
	if !utf8.Valid(raw) {
		return V1Card{}, kanbanError("board.task_document_is_not_valid_utf_8", id)
	}
	entry := Entry{
		TaskID: id,
		State:  state,
		Kind:   "large",
	}
	if legacyFile {
		entry.Path = state + "/" + id + ".md"
		entry.Document = entry.Path
		entry.Kind = "small"
	} else {
		entry.Path = state + "/" + id
		entry.Document = entry.Path + "/spec.md"
	}
	group, defaulted := ImportCardDetails(entry, raw)
	spec := string(raw)
	defaultedFlag := false
	if defaulted != "" {
		spec = defaulted
		defaultedFlag = true
	} else if legacyFile {
		normalized, _ := normalizeLegacyCard(spec)
		if len(fieldLines(normalized, FieldSize)) == 0 {
			spec = DefaultedSizeText(normalized)
			defaultedFlag = true
		} else {
			spec = normalized
		}
	}
	return V1Card{
		TaskID:        id,
		State:         state,
		LegacyFile:    legacyFile,
		Spec:          spec,
		DefaultedSize: defaultedFlag,
		Group:         group,
		Documents: map[string][]byte{
			"spec.md": []byte(spec),
		},
	}, nil
}

func resolveV1RecordOwners(
	records map[ImportRecordKey][]string,
	fileData map[string][]byte,
	groups map[string][]string,
	refs map[ImportRecordKey][]string,
) (map[ImportRecordKey][]string, error) {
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

func v1OwnersForKey(
	key ImportRecordKey,
	files []string,
	fileData map[string][]byte,
	groups map[string][]string,
	refs []string,
) ([]string, error) {
	invalid := func() error {
		return fmt.Errorf("cannot determine ownership of v1 board record %s %q", key.Kind, key.ID)
	}
	switch key.Kind {
	case "version", "execution", "review-task", "prune":
		return []string{key.ID}, nil
	case "group":
		ids := slices.Clone(groups[key.ID])
		for _, p := range files {
			var facts struct {
				TaskID  string                     `json:"task_id"`
				Members map[string]json.RawMessage `json:"members"`
			}
			if err := json.Unmarshal(fileData[p], &facts); err != nil {
				return nil, invalid()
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
	case "dispatch", "review-run", "review-batch", "review-plan":
		var metadata string
		for _, file := range files {
			if isV1PrimaryRecord(key.Kind, file) {
				metadata = file
				break
			}
		}
		if metadata == "" {
			if len(refs) > 0 {
				return refs, nil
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
		if len(refs) > 0 {
			return refs, nil
		}
	}
	return nil, invalid()
}

func v1OperationOwners(
	key ImportRecordKey,
	file string,
	fileData map[string][]byte,
	groups map[string][]string,
	owners map[ImportRecordKey][]string,
) ([]string, error) {
	invalid := func() error {
		return fmt.Errorf("cannot determine ownership of v1 board record %s %q", key.Kind, key.ID)
	}
	var op OperationRecord
	if err := json.Unmarshal(fileData[file], &op); err != nil || op.Phase != "committed" {
		return nil, invalid()
	}
	ids := slices.Collect(maps.Keys(op.Revisions))
	for _, group := range op.Groups {
		ids = append(ids, groups[group]...)
	}
	for _, changed := range op.Files {
		p := strings.ReplaceAll(changed.Path, "\\", "/")
		rec := ImportRecord(p)
		ids = append(ids, owners[rec]...)
	}
	return ids, nil
}

func isV1PrimaryRecord(kind, p string) bool {
	parts := strings.Split(p, "/")
	switch kind {
	case "dispatch":
		return true
	case "review-run":
		return len(parts) == 6 && parts[5] == "run.json"
	case "review-batch":
		return len(parts) >= 4 && parts[3] == "batches"
	case "review-plan":
		return len(parts) >= 4 && parts[3] == "plans"
	default:
		return false
	}
}

func uniqueSortedIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

func (tx *Tx) ApplyV1Snapshot(snap V1DirectorySnapshot, skipConflicts bool) (V1ImportResult, error) {
	var res V1ImportResult
	skipped := map[string]bool{}
	for _, id := range sortedMapKeys(snap.Cards) {
		card := snap.Cards[id]
		exists, err := tx.TaskExists(id)
		if err != nil {
			return V1ImportResult{}, err
		}
		if exists {
			existingRow, _, err := tx.GetTaskRow(id)
			if err != nil {
				return V1ImportResult{}, err
			}
			existingSpec, _, err := tx.ReadDocument(id, "spec.md")
			if err != nil {
				return V1ImportResult{}, err
			}
			if existingRow.Summary.State == card.State && string(existingSpec) == card.Spec {
				res.ExistingTasks = append(res.ExistingTasks, id)
				continue
			}
			if !skipConflicts {
				return V1ImportResult{}, fmt.Errorf("import conflict for task %q", id)
			}
			skipped[id] = true
			res.SkippedConflicts = append(res.SkippedConflicts, id)
			continue
		}
		rev := card.Revision
		if rev == 0 {
			rev = 1
		}
		if err := tx.PutTaskRaw(id, card.State, rev, card.OperationID, card.ContractFrozen, card.Spec, "null"); err != nil {
			return V1ImportResult{}, err
		}
		for _, docPath := range sortedMapKeys(card.Documents) {
			if docPath == "spec.md" {
				continue
			}
			if err := tx.PutDocumentNoBump(id, docPath, card.Documents[docPath]); err != nil {
				return V1ImportResult{}, err
			}
			res.ImportedFiles++
		}
		res.AddedTasks++
		res.ImportedFiles++
	}

	for _, rel := range sortedMapKeys(snap.SharedFiles) {
		key := ImportRecord(rel)
		if key.Kind == "version" || key.Kind == "operation" || key.Kind == "runtime" {
			continue
		}
		if len(skipped) > 0 && slices.ContainsFunc(snap.RecordOwners[key], func(id string) bool { return skipped[id] }) {
			continue
		}
		data := snap.SharedFiles[rel]
		if rest, ok := strings.CutPrefix(rel, ".kander/groups/"); ok {
			groupID, docPath, ok := strings.Cut(rest, "/")
			if !ok {
				return V1ImportResult{}, errors.New("invalid v1 group record path: " + rel)
			}
			if err := tx.PutGroupDocument(groupID, docPath, data); err != nil {
				return V1ImportResult{}, err
			}
			res.ImportedFiles++
		} else if rest, ok := strings.CutPrefix(rel, ".kander/issue-results/v1/"); ok {
			if err := tx.PutGroupDocument(V1IssueResultsGroup, rest, data); err != nil {
				return V1ImportResult{}, err
			}
			res.ImportedFiles++
		}
	}
	return res, nil
}
