package board

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const integrationTargetMaxBytes = 100

var (
	integrationTargetRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)
)

func ValidIntegrationTarget(value string) bool {
	if value == "" || len(value) > integrationTargetMaxBytes || !integrationTargetRe.MatchString(value) {
		return false
	}
	if value == "HEAD" || strings.Contains(value, "..") || strings.HasPrefix(value, "refs/") || strings.HasPrefix(value, "group/") {
		return false
	}
	for segment := range strings.SplitSeq(value, "/") {
		if strings.HasSuffix(segment, ".lock") || strings.HasSuffix(segment, ".") {
			return false
		}
	}
	return true
}

func integrationTargetValues(text string) []string {
	matches := metadataValueRe(FieldIntegrationTarget).FindAllStringSubmatch(CardHeader(text), -1)
	values := make([]string, len(matches))
	for i, match := range matches {
		values[i] = match[1]
	}
	return values
}

func IntegrationTargetOf(text string) (string, error) {
	values := integrationTargetValues(text)
	switch {
	case len(values) == 0:
		return "", nil
	case len(values) > 1:
		return "", kanbanError("board.pin_duplicate_field", FieldIntegrationTarget)
	case values[0] != "" && !ValidIntegrationTarget(values[0]):
		return "", kanbanError("board.integration_target_invalid", values[0])
	}
	return values[0], nil
}

func integrationTargetProblems(selected, full Board, all bool) []Problem {
	var problems []Problem
	reported := map[string]struct{}{}
	var groups map[string][]string
	for _, id := range slices.Sorted(maps.Keys(selected.Entries)) {
		entry := selected.Entries[id]
		if _, deferred := deferredCheckStates[entry.State]; deferred && !all {
			continue
		}
		text, err := selected.Document(id)
		if err != nil {
			continue
		}
		if _, err := IntegrationTargetOf(text); err != nil {
			problems = append(problems, Problem{Path: entry.Document, Message: t("board.contract_defect", id, err.Error())})
		}
		group := TaskGroupFrom(text)
		if group == "" {
			continue
		}
		if _, done := reported[group]; done {
			continue
		}
		reported[group] = struct{}{}
		if groups == nil {
			groups = taskGroupMembers(full.documents)
		}
		if message := integrationTargetMismatch(full, group, groups[group]); message != "" {
			problems = append(problems, Problem{Path: entry.Document, Message: message})
		}
	}
	return problems
}

func integrationTargetMismatch(board Board, group string, ids []string) string {
	values := map[string]struct{}{}
	var members []string
	for _, id := range ids {
		if board.Entries[id].State == "trash" {
			continue
		}
		text, err := board.Document(id)
		if err != nil {
			continue
		}
		value, err := IntegrationTargetOf(text)
		if err != nil {
			continue
		}
		if value == "" {
			value = t("board.integration_target_none")
		}
		values[value] = struct{}{}
		members = append(members, fmt.Sprintf("%s=%s", id, value))
	}
	if len(values) < 2 {
		return ""
	}
	return t("board.integration_target_group_mismatch", group, strings.Join(members, ", "))
}
