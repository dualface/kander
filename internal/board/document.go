package board

import (
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

var (
	headingRe    = regexp.MustCompile(`(?m)^## `)
	oldGroupRe   = regexp.MustCompile(`(?m)^` + FieldTaskGroup + `:[ \t]*(.*?)[ \t\r]*$`)
	completeRe   = FieldLineRe(FieldFinishedAt)
	startRe      = FieldLineRe(FieldStartedAt)
	prereqLineRe = regexp.MustCompile(`^` + MarkerPrerequisites + `[ \t]*:[ \t]*(.*?)[ \t\r]*$`)
	selfReviewRe = regexp.MustCompile(`(?m)^(?:- )?` + MarkerSelfReview + `[ \t]*:[ \t]*\S`)
	cardReviewRe = regexp.MustCompile(`(?m)^(?:- )?` + MarkerCardReview + `[ \t]*:[ \t]*\S`)
	checkboxRe   = regexp.MustCompile(`(?m)^- \[[ xX]\][ \t]*\S`)
)

var metadataValueCache sync.Map

func metadataValueRe(name string) *regexp.Regexp {
	if cached, ok := metadataValueCache.Load(name); ok {
		return cached.(*regexp.Regexp)
	}
	re := regexp.MustCompile(`(?m)^- ` + regexp.QuoteMeta(name) + `:[ \t]*(.*?)[ \t\r]*$`)
	actual, _ := metadataValueCache.LoadOrStore(name, re)
	return actual.(*regexp.Regexp)
}

// MetadataFrom reads a `- field:` metadata value from the card header; a line
// with the same spelling in a body section is ordinary text.
func MetadataFrom(text, name string) string {
	match := metadataValueRe(name).FindStringSubmatch(CardHeader(text))
	if match == nil {
		return ""
	}
	return match[1]
}

// readDocument reads the task document as UTF-8, byte for byte. Paths that compare
// disk bytes (migration, recovery, replay) use it; readers of the card's meaning
// use readCardText.
func readDocument(entry Entry) (string, error) {
	data, err := fs.ReadRegularFile(boardRootFromEntry(entry), entry.Document)
	if err != nil {
		return "", kanbanError(
			"board.task_path_must_not_contain_a_symlink_reparse_point", err.Error(),
		)
	}
	if !utf8.Valid(data) {
		return "", kanbanError("board.task_document_is_not_valid_utf_8", entry.Document)
	}
	return string(data), nil
}

// readCardText reads the task document for its meaning: a card written before the
// schema rename comes back with English schema names. The disk is not touched.
func readCardText(entry Entry) (string, error) {
	text, _, err := readCardTextLegacy(entry)
	return text, err
}

// readCardTextLegacy is readCardText that also reports whether the card on disk
// uses the legacy Chinese schema names.
func readCardTextLegacy(entry Entry) (string, bool, error) {
	text, err := readDocument(entry)
	if err != nil {
		return "", false, err
	}
	text, legacy := normalizeLegacyCard(text)
	return text, legacy, nil
}

// TitleFrom returns the first level-one heading.
func TitleFrom(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(line[2:])
		}
	}
	return untitled()
}

// SectionBody returns the body of a ## section.
func SectionBody(text, heading string) (string, bool) {
	body, ok := rawSectionBody(text, heading)
	return strings.TrimSpace(body), ok
}

func rawSectionBody(text, heading string) (string, bool) {
	re := regexp.MustCompile(`(?m)^## ` + regexp.QuoteMeta(heading) + `\s*$`)
	loc := re.FindStringIndex(text)
	if loc == nil {
		return "", false
	}
	rest := text[loc[1]:]
	next := headingRe.FindStringIndex(rest)
	end := len(text)
	if next != nil {
		end = loc[1] + next[0]
	}
	return text[loc[1]:end], true
}

func resultFrom(text string) string { return MetadataFrom(text, FieldResult) }

// TaskGroupFrom also recognizes legacy group metadata in the discussion section.
func TaskGroupFrom(text string) string {
	if value := MetadataFrom(text, FieldTaskGroup); value != "" {
		return value
	}
	return legacyTaskGroupFrom(text)
}

// legacyTaskGroupFrom reads the group value from the discussion section, which
// older cards used instead of the metadata field.
func legacyTaskGroupFrom(text string) string {
	discussion, ok := SectionBody(text, SectionDiscussion)
	if !ok {
		return ""
	}
	match := oldGroupRe.FindStringSubmatch(discussion)
	if match == nil {
		return ""
	}
	return match[1]
}

func taskGroupFrom(text string) string { return TaskGroupFrom(text) }

func prerequisiteIDsFrom(text, taskID string) ([]string, error) {
	discussion, ok := SectionBody(text, SectionDiscussion)
	if !ok {
		return nil, nil
	}
	lines := strings.Split(discussion, "\n")
	var positions []int
	for i, line := range lines {
		if HasMarkerPrefix(line, MarkerPrerequisites) {
			positions = append(positions, i)
		}
	}
	if len(positions) == 0 {
		return nil, nil
	}
	first := strings.TrimSpace(lines[0])
	if (first != "```" && first != "```text") || len(positions) != 1 || positions[0] != 1 {
		return nil, kanbanError(
			"board.task_has_invalid_prerequisite_syntax_it_must_be_in", taskID,
		)
	}
	if len(lines) < 3 || strings.TrimSpace(lines[2]) != "```" {
		return nil, kanbanError(
			"board.task_has_invalid_prerequisite_syntax_close_the_code_block", taskID,
		)
	}
	match := prereqLineRe.FindStringSubmatch(strings.TrimSpace(lines[1]))
	if match == nil || match[1] == "" {
		return nil, kanbanError(
			"board.task_has_invalid_prerequisite_syntax_use_n_a_for", taskID,
		)
	}
	value := match[1]
	if value == "N/A" {
		return nil, nil
	}
	raw := strings.Split(value, ",")
	values := make([]string, len(raw))
	for i, part := range raw {
		values[i] = strings.TrimSpace(part)
	}
	for _, part := range values {
		if part == "" || !(taskIDRe.MatchString(part) || taskGroupRe.MatchString(part)) {
			return nil, kanbanError(
				"board.task_has_invalid_prerequisite_syntax", taskID, value,
			)
		}
	}
	return values, nil
}

func completionMetadata(text string) (string, error) {
	value := nowStamp()
	header := CardHeader(text)
	matches := completeRe.FindAllStringIndex(header, -1)
	if len(matches) == 1 {
		return editHeader(text, func(h string) string {
			return completeRe.ReplaceAllString(h, RenderField(FieldFinishedAt, value))
		}), nil
	}
	if len(matches) > 1 {
		return "", kanbanError("board.task_document_must_contain_exactly_one_completion_time_metadata")
	}
	started := startRe.FindAllStringIndex(header, -1)
	if len(started) != 1 {
		return "", kanbanError("board.task_document_must_contain_exactly_one_start_time_metadata")
	}
	replaced := false
	return editHeader(text, func(h string) string {
		return startRe.ReplaceAllStringFunc(h, func(s string) string {
			if replaced {
				return s
			}
			replaced = true
			return s + "\n" + RenderField(FieldFinishedAt, value)
		})
	}), nil
}

func incompleteReadySections(text string) []string {
	var missing []string
	for _, heading := range readySections {
		body, ok := SectionBody(text, heading)
		if !ok || body == "" || ContainsPlaceholder(body) {
			missing = append(missing, heading)
		}
	}
	return missing
}

func lacksAcceptanceItems(text string) bool {
	body, ok := SectionBody(text, SectionAcceptanceCriteria)
	return ok && !checkboxRe.MatchString(body)
}

func validateReady(text string) error {
	if missing := incompleteReadySections(text); len(missing) > 0 {
		return kanbanError("board.task_does_not_meet_todo_requirements", strings.Join(missing, ", "))
	}
	if lacksAcceptanceItems(text) {
		return kanbanError("board.task_requires_acceptance_items")
	}
	return nil
}

// validateReviewRecords checks that the post-creation self-review (plus the independent card review for large cards and task-group member cards) left a
// machine-checkable conclusion line in the card's discussion section. It only proves the step was explicitly acknowledged, never its quality.
func validateReviewRecords(entry Entry, text string) error {
	discussion, ok := SectionBody(text, SectionDiscussion)
	if !ok || !selfReviewRe.MatchString(discussion) {
		return kanbanError("board.task_requires_self_review_record")
	}
	if RequiresCardReview(entry.Kind, text) {
		if !cardReviewRe.MatchString(discussion) {
			return kanbanError("board.task_requires_card_review_record")
		}
	}
	return nil
}

func storedTerminalResult(target, text string) bool {
	return workflow.CompletionAllows(completionevidence.StoredTerminalResult{
		Target: moveTargets[target], Result: moveResults[resultFrom(text)],
	})
}

func validateTarget(entry Entry, targetState, text string) error {
	switch targetState {
	case "todo":
		if err := validateReady(text); err != nil {
			return err
		}
		if err := validateAssessment(text); err != nil {
			return err
		}
		if err := validateReviewRecords(entry, text); err != nil {
			return err
		}
		if _, err := IntegrationTargetOf(text); err != nil {
			return err
		}
		return cardPinProblem(text)
	case "review":
		if MetadataFrom(text, FieldTaskBranch) == "" {
			return kanbanError("board.before_moving_to_review_set")
		}
	case "done":
		if !storedTerminalResult(targetState, text) {
			return kanbanError("board.before_moving_to_done_set_completed")
		}
		if !UsesReport(entry.Kind, text) {
			summary, ok := SectionBody(text, SectionSummary)
			if !ok || summary == "" || ContainsPlaceholder(summary) {
				return kanbanError("board.complete_the_summary_before_moving_a_small_task_to")
			}
		} else {
			report := filepath.Join(entry.Path, "report.md")
			data, err := fs.ReadRegularFile(boardRootFromEntry(entry), report)
			if err != nil {
				if isNotExist(err) {
					return kanbanError("board.complete_report_md_before_moving_a_large_task_to")
				}
				return kanbanError("board.cannot_read_large_task_report_md", err.Error())
			}
			if !utf8.Valid(data) {
				return kanbanError("board.large_task_report_md_is_not_valid_utf_8", report)
			}
			if strings.TrimSpace(string(data)) == "" {
				return kanbanError("board.complete_report_md_before_moving_a_large_task_to")
			}
		}
	case "archived":
		if !storedTerminalResult(targetState, text) {
			allowed := "cancelled, completed, duplicate, wontfix"
			return kanbanError("board.before_moving_to_archived_set_a_valid_result", allowed)
		}
	case "trash":
		if !storedTerminalResult(targetState, text) {
			return kanbanError("board.before_moving_to_trash_set_trashed")
		}
	}
	return nil
}
