package board

import (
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
