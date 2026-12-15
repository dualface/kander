package board

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/statemachine/issueimport"
)

var boardImportParams = issueimport.Params{MaxAnchors: 2}

const MaxImportSlug = 80

const (
	maxImportSourceKeyBytes = 512
	maxImportLanguageRunes  = 64
	maxImportTitleRunes     = 1024
)

var importFields = []string{
	FieldType, FieldSize, FieldDifficulty, FieldRisk, FieldScale, FieldTaskGroup, FieldLanguage, FieldCreatedAt,
	FieldSubmitter, FieldAssignee, FieldDecisionMode, FieldOwner, FieldSession, FieldWindow, FieldStartedAt, FieldFinishedAt,
	FieldTaskBranch, FieldResult,
}

var importRecordMarkers = []string{MarkerSelfReview, MarkerCardReview, MarkerPrerequisites}

type ImportFile struct {
	Name string
	Data []byte
}

type ImportContract struct {
	Goal               string
	UserDecisions      string
	ExpectedOutcome    string
	AcceptanceCriteria string
	ThreatModel        string
	OutOfScope         string
	Discussion         string
}

type ImportRequest struct {
	SourceKey  string
	Slug       string
	Title      string
	Kind       string
	Language   string
	Submitter  string
	Large      bool
	Assessment *Assessment
	Contract   ImportContract
	Files      []ImportFile
	Existing   func(board Board) (Entry, bool, error)
}

type ImportResult struct {
	TaskID    string
	State     string
	Path      string
	Existing  bool
	SourceKey string
}

func TaskTypes() []string {
	out := make([]string, 0, len(typeNames))
	for name := range typeNames {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func importTaskID(st issueimport.State, canonical, alternative string, view Board) (string, issueimport.State) {
	decided, ok := issueimport.Step(st, issueimport.Decide{
		IdentityValid:   true,
		CanonicalFree:   importIDFree(canonical, view),
		AlternativeFree: importIDFree(alternative, view),
	}, boardImportParams)
	if !ok {
		return "", st
	}
	switch decided.Decision {
	case issueimport.DecisionCreateCanonical:
		return canonical, decided
	case issueimport.DecisionCreateAlternative:
		return alternative, decided
	default:
		return "", decided
	}
}

func importIDFree(id string, view Board) bool {
	if _, taken := view.Entries[id]; taken {
		return false
	}
	_, blocked := view.Blocked[id]
	return !blocked
}

func importHash(sourceKey string) string {
	sum := sha256.Sum256([]byte(sourceKey))
	return hex.EncodeToString(sum[:4])
}

func validateImportRequest(request ImportRequest) error {
	if err := validateImportSourceKey(request.SourceKey); err != nil {
		return err
	}
	if !slugRe.MatchString(request.Slug) {
		return kanbanError("board.slug_may_contain_only_lowercase_ascii_letters_digits_and")
	}
	if len(request.Slug) > MaxImportSlug {
		return kanbanError("board.import_slug_is_too_long", request.Slug)
	}
	if err := validateImportTitle(request.Title); err != nil {
		return err
	}
	if _, ok := typeNames[request.Kind]; !ok {
		return kanbanError("board.unknown_task_type", request.Kind)
	}
	if err := validateImportLanguage(request.Language); err != nil {
		return err
	}
	if len(request.Files) == 0 {
		return kanbanError("board.import_requires_at_least_one_source_attachment")
	}
	for _, file := range request.Files {
		if !utf8.Valid(file.Data) {
			return kanbanError("board.import_attachment_is_not_valid_utf_8", file.Name)
		}
	}
	sections := []struct {
		name string
		body string
	}{
		{SectionGoal, request.Contract.Goal},
		{SectionUserDecisions, request.Contract.UserDecisions},
		{SectionExpectedOutcome, request.Contract.ExpectedOutcome},
		{SectionAcceptanceCriteria, request.Contract.AcceptanceCriteria},
		{SectionThreatModel, request.Contract.ThreatModel},
		{SectionOutOfScope, request.Contract.OutOfScope},
		{SectionDiscussion, request.Contract.Discussion},
	}
	for _, section := range sections {
		if err := validateImportSection(section.name, section.body); err != nil {
			return err
		}
	}
	if !checkboxRe.MatchString(request.Contract.AcceptanceCriteria) {
		return kanbanError("board.import_acceptance_criteria_requires_items")
	}
	return nil
}

func validateImportSourceKey(value string) error {
	if value == "" || len(value) > maxImportSourceKeyBytes || !utf8.ValidString(value) {
		return kanbanError("board.import_source_key_is_invalid")
	}
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return kanbanError("board.import_source_key_is_invalid")
		}
	}
	return nil
}

func validateImportTitle(value string) error {
	if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\r\n") || !utf8.ValidString(value) {
		return kanbanError("board.title_must_not_be_empty_or_contain_newlines")
	}
	if utf8.RuneCountInString(value) > maxImportTitleRunes {
		return kanbanError("board.import_title_is_too_long")
	}
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return kanbanError("board.title_must_not_be_empty_or_contain_newlines")
		}
	}
	return nil
}

func validateImportLanguage(value string) error {
	if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\r\n") || !utf8.ValidString(value) {
		return kanbanError("board.import_language_is_invalid")
	}
	if utf8.RuneCountInString(value) > maxImportLanguageRunes {
		return kanbanError("board.import_language_is_invalid")
	}
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return kanbanError("board.import_language_is_invalid")
		}
	}
	return nil
}

func validateImportSection(name, body string) error {
	if strings.TrimSpace(body) == "" {
		return kanbanError("board.import_contract_section_must_not_be_empty", name)
	}
	if ContainsPlaceholder(body) {
		return kanbanError("board.import_contract_section_must_not_contain_placeholders", name)
	}
	if headingRe.MatchString(body) {
		return kanbanError("board.import_contract_section_must_not_contain_headings", name)
	}
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		value := strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
		for _, field := range importFields {
			if strings.HasPrefix(value, field+":") {
				return kanbanError("board.import_contract_section_must_not_rewrite_metadata", name)
			}
		}
		for _, marker := range importRecordMarkers {
			if HasMarkerPrefix(trimmed, marker) {
				return kanbanError("board.import_contract_section_must_not_carry_records", name)
			}
		}
	}
	return nil
}
