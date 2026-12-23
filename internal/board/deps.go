package board

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

type legacyGroupProblemError struct {
	err error
}

func (e *legacyGroupProblemError) Error() string { return e.err.Error() }
func (e *legacyGroupProblemError) Unwrap() error { return e.err }

func taskGroupMembers(documents map[string]string) map[string][]string {
	members := map[string][]string{}
	for taskID, text := range documents {
		if group := taskGroupFrom(text); group != "" {
			members[group] = append(members[group], taskID)
		}
	}
	for group, ids := range members {
		sort.Strings(ids)
		members[group] = ids
	}
	return members
}

func dependencyMembership(board Board, documents map[string]string) func() Membership {
	return sync.OnceValue(func() Membership {
		membership := board.GroupMembership()
		if len(membership.Groups) == 0 {
			membership.Groups = taskGroupMembers(documents)
		}
		return membership
	})
}

func expandLegacyGroupPrerequisites(loadMembership func() Membership, prerequisiteIDs []string) (map[string][]string, error) {
	var prerequisiteGroups []string
	for _, id := range prerequisiteIDs {
		if taskGroupRe.MatchString(id) {
			prerequisiteGroups = append(prerequisiteGroups, id)
		}
	}
	if len(prerequisiteGroups) == 0 {
		return nil, nil
	}
	membership := loadMembership()
	if err := membership.ErrFor(prerequisiteGroups...); err != nil {
		return nil, err
	}
	return membership.Groups, nil
}

func TaskDependenciesOf(entry Entry, board Board, documents map[string]string) (TaskDependencies, error) {
	texts := documents
	if texts == nil {
		texts = map[string]string{}
		for taskID := range board.Entries {
			text, err := board.Document(taskID)
			if err != nil {
				return TaskDependencies{}, err
			}
			texts[taskID] = text
		}
	}
	return taskDependencies(entry, board, texts, dependencyMembership(board, texts))
}

func taskDependencies(entry Entry, board Board, texts map[string]string, membership func() Membership) (TaskDependencies, error) {
	prerequisiteIDs, err := prerequisiteIDsFrom(texts[entry.TaskID], entry.TaskID)
	if err != nil {
		return TaskDependencies{}, err
	}
	if len(prerequisiteIDs) == 0 {
		return TaskDependencies{}, nil
	}
	sourceGroup := taskGroupFrom(texts[entry.TaskID])
	for _, prerequisiteID := range prerequisiteIDs {
		if taskGroupRe.MatchString(prerequisiteID) {
			continue
		}
		if _, ok := board.Entries[prerequisiteID]; !ok {
			return TaskDependencies{}, kanbanError(
				"board.task_references_a_missing_prerequisite_id", entry.TaskID, prerequisiteID,
			)
		}
	}
	groupMembers, err := expandLegacyGroupPrerequisites(membership, prerequisiteIDs)
	if err != nil {
		return TaskDependencies{}, &legacyGroupProblemError{err: err}
	}
	var internalTasks, externalTasks, groups, expanded []string
	for _, prerequisiteID := range prerequisiteIDs {
		if taskGroupRe.MatchString(prerequisiteID) {
			members := groupMembers[prerequisiteID]
			if len(members) == 0 {
				return TaskDependencies{}, &legacyGroupProblemError{
					err: kanbanError("board.task_references_a_missing_prerequisite_id", entry.TaskID, prerequisiteID),
				}
			}
			groups = append(groups, prerequisiteID)
			expanded = append(expanded, members...)
			continue
		}
		prerequisite := board.Entries[prerequisiteID]
		prerequisiteGroup := taskGroupFrom(texts[prerequisite.TaskID])
		if sourceGroup != "" && prerequisiteGroup == sourceGroup {
			internalTasks = append(internalTasks, prerequisiteID)
		} else {
			externalTasks = append(externalTasks, prerequisiteID)
		}
		expanded = append(expanded, prerequisiteID)
	}
	return TaskDependencies{
		PrerequisiteIDs: prerequisiteIDs,
		InternalTasks:   internalTasks,
		ExternalTasks:   externalTasks,
		TaskGroups:      groups,
		ExpandedTaskIDs: uniqueKeepOrder(expanded),
	}, nil
}

func ValidateTaskDependencyGraph(board Board, taskID string, documents map[string]string) (TaskDependencies, error) {
	texts := documents
	if texts == nil {
		texts = map[string]string{}
		for id := range board.Entries {
			text, err := board.Document(id)
			if err != nil {
				return TaskDependencies{}, err
			}
			texts[id] = text
		}
	}
	return validateTaskDependencyGraphWith(board, taskID, cachedRawDependencies(board, texts))
}

func cachedRawDependencies(board Board, texts map[string]string) dependencyLookup {
	type result struct {
		deps TaskDependencies
		err  error
	}
	cache := make(map[string]result)
	membership := dependencyMembership(board, texts)
	return func(id string) (TaskDependencies, error) {
		if r, ok := cache[id]; ok {
			return r.deps, r.err
		}
		deps, err := taskDependencies(board.Entries[id], board, texts, membership)
		cache[id] = result{deps, err}
		return deps, err
	}
}

func validateTaskDependencyGraphWith(board Board, taskID string, resolve dependencyLookup) (TaskDependencies, error) {
	if _, ok := board.Entries[taskID]; !ok {
		return TaskDependencies{}, kanbanError("board.task_does_not_exist", taskID)
	}
	rootDeps, err := resolve(taskID)
	if err != nil {
		return TaskDependencies{}, err
	}
	if len(rootDeps.ExpandedTaskIDs) == 0 {
		return rootDeps, nil
	}
	var visiting []string
	visited := map[string]struct{}{}
	var visit func(string) error
	visit = func(currentID string) error {
		if _, ok := visited[currentID]; ok {
			return nil
		}
		for i, seen := range visiting {
			if seen == currentID {
				cycle := append(append([]string{}, visiting[i:]...), currentID)
				return kanbanError("board.dependency_cycle", strings.Join(cycle, " -> "))
			}
		}
		visiting = append(visiting, currentID)
		var deps TaskDependencies
		if currentID == taskID {
			deps = rootDeps
		} else {
			var err error
			deps, err = resolve(currentID)
			if err != nil {
				return err
			}
		}
		for _, nextID := range deps.ExpandedTaskIDs {
			if err := visit(nextID); err != nil {
				return err
			}
		}
		visiting = visiting[:len(visiting)-1]
		visited[currentID] = struct{}{}
		return nil
	}
	if err := visit(taskID); err != nil {
		return TaskDependencies{}, err
	}
	return rootDeps, nil
}

var contractCheckStates = map[string]struct{}{"todo": {}, "working": {}, "handed_off": {}, "review": {}}

func contractProblems(board Board) []Problem {
	ids := make([]string, 0, len(board.Entries))
	for taskID := range board.Entries {
		ids = append(ids, taskID)
	}
	sort.Strings(ids)
	var problems []Problem
	for _, taskID := range ids {
		entry := board.Entries[taskID]
		if _, ok := contractCheckStates[entry.State]; !ok {
			continue
		}
		text, err := board.Document(entry.TaskID)
		if err != nil {

			continue
		}
		var defects []string
		if missing := incompleteReadySections(text); len(missing) > 0 {
			defects = append(defects, t("board.contract_sections_incomplete", strings.Join(missing, ", ")))
		}
		if lacksAcceptanceItems(text) {
			defects = append(defects, t("board.task_requires_acceptance_items"))
		}
		if err := cardPinProblem(text); err != nil {
			defects = append(defects, err.Error())
		}
		for _, defect := range defects {
			problems = append(problems, Problem{
				Path:    entry.Document,
				Message: t("board.contract_defect", taskID, defect),
			})
		}
	}
	return problems
}

type dependencyLookup func(string) (TaskDependencies, error)

func boardDependencies(board Board) dependencyLookup {
	type result struct {
		deps TaskDependencies
		err  error
	}
	cache := make(map[string]result)
	membership := dependencyMembership(board, board.documents)
	return func(id string) (TaskDependencies, error) {
		if r, ok := cache[id]; ok {
			return r.deps, r.err
		}
		if _, err := board.Document(id); err != nil {
			return TaskDependencies{}, err
		}
		deps, err := taskDependencies(board.Entries[id], board, board.documents, membership)
		cache[id] = result{deps, err}
		return deps, err
	}
}

func dependencyProblems(board Board, selected map[string]struct{}, skipStates map[string]struct{}) []Problem {
	resolve := boardDependencies(board)
	var roots []string
	if selected != nil {
		for taskID := range selected {
			roots = append(roots, taskID)
		}
	} else {
		for taskID := range board.Entries {
			roots = append(roots, taskID)
		}
	}
	sort.Strings(roots)
	if len(skipStates) > 0 {
		filtered := roots[:0]
		for _, taskID := range roots {
			entry, ok := board.Entries[taskID]
			if !ok {
				continue
			}
			_, skipped := skipStates[entry.State]
			_, must := selected[taskID]
			if !skipped || (selected != nil && must) {
				filtered = append(filtered, taskID)
			}
		}
		roots = filtered
	}
	mustCheck := map[string]struct{}{}
	for _, taskID := range roots {
		mustCheck[taskID] = struct{}{}
	}
	var problems []Problem
	reportedErrors := map[string]struct{}{}
	reportedCycles := map[string]struct{}{}
	var visiting []string
	visited := map[string]struct{}{}

	var visit func(string)
	visit = func(taskID string) {
		entry, ok := board.Entries[taskID]
		if ok {
			if _, skipped := skipStates[entry.State]; skipped {
				if _, must := mustCheck[taskID]; !must {
					visited[taskID] = struct{}{}
					return
				}
			}
		}
		if _, ok := visited[taskID]; ok {
			return
		}
		for i, current := range visiting {
			if current == taskID {
				cycle := append(append([]string{}, visiting[i:]...), taskID)
				key := strings.Join(cycle, " -> ")
				if _, seen := reportedCycles[key]; !seen {
					reportedCycles[key] = struct{}{}
					source := board.Entries[visiting[len(visiting)-1]]
					related := make([]string, 0, len(cycle))
					for _, member := range cycle[:len(cycle)-1] {
						related = append(related, board.Entries[member].Path)
					}
					problems = append(problems, Problem{
						Path:         source.Path,
						Message:      t("board.dependency_cycle", key),
						RelatedPaths: related,
					})
				}
				return
			}
		}
		visiting = append(visiting, taskID)
		deps, err := resolve(taskID)
		if err != nil {
			if _, seen := reportedErrors[taskID]; !seen {
				reportedErrors[taskID] = struct{}{}
				var lgErr *legacyGroupProblemError
				problems = append(problems, Problem{
					Path:        board.Entries[taskID].Path,
					Message:     err.Error(),
					legacyGroup: errors.As(err, &lgErr),
				})
			}
		} else {
			for _, prerequisiteID := range deps.ExpandedTaskIDs {
				visit(prerequisiteID)
			}
		}
		visiting = visiting[:len(visiting)-1]
		visited[taskID] = struct{}{}
	}

	for _, root := range roots {
		if _, ok := board.Entries[root]; ok {
			visit(root)
		}
	}
	problems = append(problems, handoffProblems(board, selected, skipStates, resolve)...)
	return problems
}
