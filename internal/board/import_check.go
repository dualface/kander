package board

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

type ImportFinding struct {
	TaskIDs []string
	Message string
}

type ImportCheck struct {
	Warnings      []ImportFinding
	Blocking      []string
	BlockingPaths []string
}

var closedImportStates = map[string]struct{}{"done": {}, "archived": {}, "trash": {}}

func classifyImportProblems(board Board, problems []Problem) ImportCheck {
	var check ImportCheck
	seen := map[string]struct{}{}
	for _, problem := range problems {
		if problem.Key != "" {
			if _, again := seen[problem.Key]; again {
				continue
			}
			seen[problem.Key] = struct{}{}
		}
		if problem.legacyGroup || involvesLegacyGroupCard(board, problem) {
			ids := problemTaskIDs(board, problem)
			check.Warnings = append(check.Warnings, ImportFinding{TaskIDs: ids, Message: problem.Message})
			continue
		}
		if ids, ok := closedProblemTasks(board, problem); ok {
			check.Warnings = append(check.Warnings, ImportFinding{TaskIDs: ids, Message: problem.Message})
			continue
		}
		check.Blocking = append(check.Blocking, t("board.invalid", problem.Message))
		check.BlockingPaths = append(check.BlockingPaths, problem.Path)
		check.BlockingPaths = append(check.BlockingPaths, problem.RelatedPaths...)
	}
	sort.Strings(check.Blocking)
	slices.Sort(check.BlockingPaths)
	check.BlockingPaths = slices.Compact(check.BlockingPaths)
	sort.Slice(check.Warnings, func(i, j int) bool {
		a, b := check.Warnings[i], check.Warnings[j]
		if joined, other := strings.Join(a.TaskIDs, ","), strings.Join(b.TaskIDs, ","); joined != other {
			return joined < other
		}
		return a.Message < b.Message
	})
	return check
}

func involvesLegacyGroupCard(board Board, problem Problem) bool {
	for _, path := range append([]string{problem.Path}, problem.RelatedPaths...) {
		if path == "" {
			continue
		}
		id, ok := problemTask(board, path)
		if !ok {
			continue
		}
		if text, err := board.Document(id); err == nil && IsLegacyGroupCard(text) {
			return true
		}
	}
	return false
}

func problemTaskIDs(board Board, problem Problem) []string {
	seen := map[string]struct{}{}
	for _, path := range append([]string{problem.Path}, problem.RelatedPaths...) {
		if path == "" {
			continue
		}
		if id, ok := problemTask(board, path); ok {
			seen[id] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return []string{}
	}
	return slices.Sorted(maps.Keys(seen))
}

func (r *ReadTx) collectLegacyGroupImportProblems(fullBoard Board) ([]Problem, error) {
	var problems []Problem
	groupMembers := map[string][]string{}
	cardGroup := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(fullBoard.Entries)) {
		text, err := fullBoard.Document(id)
		if err != nil {
			continue
		}
		lines := fieldLines(text, FieldTaskGroup)
		group := TaskGroupFrom(text)
		switch {
		case len(lines) > 1:
			problems = append(problems, Problem{
				Path:        fullBoard.Entries[id].Document,
				Message:     fmt.Sprintf("%s: duplicate TASK_GROUP", id),
				legacyGroup: true,
			})
		case group != "" && !ValidTaskGroup(group):
			problems = append(problems, Problem{
				Path:        fullBoard.Entries[id].Document,
				Message:     fmt.Sprintf("%s: invalid TASK_GROUP: %s", id, group),
				legacyGroup: true,
			})
		case group != "":
			cardGroup[id] = group
			groupMembers[group] = append(groupMembers[group], id)
		}
	}
	err := r.runBoardReadTx(func(tx *Transaction) error {
		groups, err := r.ListGroupIDs()
		if err != nil {
			return err
		}
		slices.Sort(groups)
		for _, group := range groups {
			if !ValidTaskGroup(group) || strings.HasPrefix(group, "00000000-") {
				continue
			}
			members := groupMembers[group]
			memberPaths := make([]string, 0, len(members))
			for _, id := range members {
				memberPaths = append(memberPaths, fullBoard.Entries[id].Path)
			}
			c, found, err := readCheckpoint(tx, group)
			if err != nil {
				problems = append(problems, Problem{
					RelatedPaths: memberPaths,
					Message:      fmt.Sprintf("%s: %s", group, err.Error()),
					legacyGroup:  true,
				})
				continue
			}
			if !found {
				paths, err := r.ListGroupDocuments(group, "checkpoints/")
				if err != nil {
					return err
				}
				if len(paths) > 0 {
					problems = append(problems, Problem{
						RelatedPaths: memberPaths,
						Message:      fmt.Sprintf("%s: checkpoint.json missing while checkpoints/ history exists", group),
						legacyGroup:  true,
					})
				}
				continue
			}
			for _, mid := range checkpointIDs(c) {
				entry, exists := fullBoard.Entries[mid]
				if !exists || cardGroup[mid] != group {
					p := ""
					if exists {
						p = entry.Path
					}
					problems = append(problems, Problem{
						Path:        p,
						Message:     fmt.Sprintf("%s: checkpoint member %s does not match board cards", group, mid),
						legacyGroup: true,
					})
					continue
				}
				if c.Members[mid].Revision > fullBoard.revisions[mid] {
					problems = append(problems, Problem{
						Path:        entry.Path,
						Message:     fmt.Sprintf("%s: checkpoint revision for %s exceeds card revision", group, mid),
						legacyGroup: true,
					})
				}
			}
			for _, mid := range members {
				if _, ok := c.Members[mid]; !ok {
					problems = append(problems, Problem{
						Path:        fullBoard.Entries[mid].Path,
						Message:     fmt.Sprintf("%s: card %s is missing from checkpoint", group, mid),
						legacyGroup: true,
					})
				}
			}
		}
		for _, id := range slices.Sorted(maps.Keys(fullBoard.Entries)) {
			docs, err := r.ListDocumentsWithPrefix(id, "dispatches/")
			if err != nil {
				return err
			}
			s, err := r.Snapshot(id)
			if err != nil {
				continue
			}
			seenErr := map[string]bool{}
			if len(docs) > 0 {
				if _, derr := dispatchRounds(tx, s); derr != nil {
					seenErr[derr.Error()] = true
					problems = append(problems, Problem{
						Path:        s.Entry.Path,
						Message:     fmt.Sprintf("%s: %s", id, derr.Error()),
						legacyGroup: true,
					})
				}
			}
			if auth := authFrom(s.Text); auth != (ExecutionAuthorization{}) {
				if _, serr := snapshotDispatch(tx, id, s.Text, s.Revision); serr != nil && !seenErr[serr.Error()] {
					problems = append(problems, Problem{
						Path:        s.Entry.Path,
						Message:     fmt.Sprintf("%s: %s", id, serr.Error()),
						legacyGroup: true,
					})
				}
			}
		}
		regPaths, err := r.ListGroupDocuments(dispatchRegistry, "")
		if err != nil {
			return err
		}
		slices.Sort(regPaths)
		for _, p := range regPaths {
			raw, ok, err := r.ReadGroupDocument(dispatchRegistry, p)
			if err != nil || !ok {
				continue
			}
			var reg struct {
				TaskID string `json:"task_id"`
			}
			if json.Unmarshal(raw, &reg) != nil || reg.TaskID == "" {
				problems = append(problems, Problem{
					Message:     fmt.Sprintf("%s/%s: invalid dispatch registry entry", dispatchRegistry, p),
					legacyGroup: true,
				})
				continue
			}
			dispatchID := strings.TrimSuffix(p, ".json")
			docs, err := r.ListDocumentsWithPrefix(reg.TaskID, "dispatches/"+dispatchID+"/")
			if err != nil {
				return err
			}
			if len(docs) == 0 {
				entryPath := ""
				if entry, ok := fullBoard.Entries[reg.TaskID]; ok {
					entryPath = entry.Path
				}
				problems = append(problems, Problem{
					Path:        entryPath,
					Message:     fmt.Sprintf("%s: dispatch registry entry %s has no card dispatch files", reg.TaskID, dispatchID),
					legacyGroup: true,
				})
			}
		}
		return nil
	})
	return problems, err
}

func closedProblemTasks(board Board, problem Problem) ([]string, bool) {
	seen := map[string]struct{}{}
	for _, path := range append([]string{problem.Path}, problem.RelatedPaths...) {
		id, ok := problemTask(board, path)
		if !ok {
			return nil, false
		}
		seen[id] = struct{}{}
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		if _, closed := closedImportStates[board.Entries[id].State]; !closed {
			return nil, false
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, true
}

func problemTask(board Board, path string) (string, bool) {
	if _, ok := board.Entries[path]; ok {
		return path, true
	}
	for id, entry := range board.Entries {
		if path == entry.Path || path == entry.Document || strings.HasPrefix(path, entry.Path+string(filepath.Separator)) {
			return id, true
		}
	}
	return "", false
}

type SizeDefault struct {
	TaskID   string
	Document string
	Original string
}

const DefaultSize = "large"

func DefaultedSizeText(before string) string { return addSize(before, DefaultSize) }
