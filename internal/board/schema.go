package board

import (
	"regexp"
	"strings"
	"sync"
)

const (
	FieldType              = "TYPE"
	FieldSize              = "SIZE"
	FieldDifficulty        = "DIFFICULTY"
	FieldRisk              = "RISK"
	FieldScale             = "SCALE"
	FieldTaskGroup         = "TASK_GROUP"
	FieldHandoffTo         = "HANDOFF_TO"
	FieldLanguage          = "LANGUAGE"
	FieldCreatedAt         = "CREATED_AT"
	FieldSubmitter         = "SUBMITTER"
	FieldRequest           = "REQUEST"
	FieldAssignee          = "ASSIGNEE"
	FieldDecisionMode      = "DECISION_MODE"
	FieldOwner             = "OWNER"
	FieldSession           = "SESSION"
	FieldWindow            = "WINDOW"
	FieldStartedAt         = "STARTED_AT"
	FieldFinishedAt        = "FINISHED_AT"
	FieldTaskBranch        = "TASK_BRANCH"
	FieldResult            = "RESULT"
	FieldIntegrationTarget = "INTEGRATION_TARGET"
)

const (
	SectionGoal               = "GOAL"
	SectionUserDecisions      = "USER_DECISIONS"
	SectionExpectedOutcome    = "EXPECTED_OUTCOME"
	SectionAcceptanceCriteria = "ACCEPTANCE_CRITERIA"
	SectionThreatModel        = "THREAT_MODEL"
	SectionOutOfScope         = "OUT_OF_SCOPE"
	SectionDiscussion         = "DISCUSSION"
	SectionImplementation     = "IMPLEMENTATION"
	SectionSummary            = "SUMMARY"
	SectionDecisions          = "DECISIONS"
	SectionConfirmations      = "CONFIRMATIONS"
)

const (
	MarkerSelfReview         = "SELF_REVIEW"
	MarkerCardReview         = "CARD_REVIEW"
	MarkerPrerequisites      = "PREREQUISITES"
	MarkerSubmitterQuestions = "SUBMITTER_QUESTIONS"
	Placeholder              = "<FILL_IN>"
)

var fieldLineCache sync.Map

func FieldLineRe(name string) *regexp.Regexp {
	if cached, ok := fieldLineCache.Load(name); ok {
		return cached.(*regexp.Regexp)
	}
	re := regexp.MustCompile(`(?m)^- ` + regexp.QuoteMeta(name) + `:.*$`)
	fieldLineCache.Store(name, re)
	return re
}

func editHeader(text string, edit func(header string) string) string {
	header := CardHeader(text)
	return edit(header) + text[len(header):]
}

func RenderField(name, value string) string {
	line := "- " + name + ": " + value
	return strings.TrimRight(line, " ")
}

func ContainsPlaceholder(body string) bool {
	return strings.Contains(body, Placeholder)
}

func HasMarkerPrefix(line, marker string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), marker)
}
