package board

import (
	"embed"
	"strings"
	"text/template"

	"github.com/dualface/kander/v2/internal/config"
)

//go:embed templates/*.md.tmpl
var templateFS embed.FS

// contractTemplates renders the card skeleton. The token names come from the
// schema constants rather than from literals in the Markdown, so a renamed token
// cannot leave the template and the gates that validate it out of step.
var contractTemplates = template.Must(
	template.ParseFS(templateFS, "templates/*.md.tmpl"),
)

// templateFields and templateSections give the templates short handles for the
// schema constants.
type templateFields struct {
	Type, Size, Difficulty, Risk, Scale, TaskGroup, Language, CreatedAt, Owner, Session, Window string
	StartedAt, FinishedAt, TaskBranch, Result                                                   string
	Submitter, Request, Assignee, DecisionMode                                                  string
}

type templateSections struct {
	Goal, UserDecisions, ExpectedOutcome, AcceptanceCriteria string
	ThreatModel, OutOfScope, Discussion                      string
	Implementation, Summary                                  string
}

type templateBodies struct {
	Goal, UserDecisions, ExpectedOutcome, AcceptanceCriteria string
	ThreatModel, OutOfScope, Discussion                      string
}

type templateData struct {
	Title               string
	Type                string
	Size                string
	HasAssessment       bool
	Difficulty          string
	Risk                string
	Scale               string
	Language            string
	LanguageConstraint  string
	Created             string
	Submitter           string
	RequestDocument     string
	DefaultDecisionMode DecisionMode
	Placeholder         string
	F                   templateFields
	S                   templateSections
	Bodies              templateBodies
}

func newTemplateData(title, taskType, language, created string) templateData {
	return templateData{
		Title:               title,
		Type:                taskType,
		Language:            language,
		LanguageConstraint:  config.LanguageConstraint(language),
		Created:             created,
		DefaultDecisionMode: DecisionModeLeader,
		Placeholder:         Placeholder,
		F: templateFields{
			Type: FieldType, Size: FieldSize, Difficulty: FieldDifficulty, Risk: FieldRisk, Scale: FieldScale,
			TaskGroup: FieldTaskGroup, Language: FieldLanguage, CreatedAt: FieldCreatedAt,
			Submitter: FieldSubmitter, Request: FieldRequest, Assignee: FieldAssignee, DecisionMode: FieldDecisionMode,
			Owner: FieldOwner, Session: FieldSession, Window: FieldWindow,
			StartedAt: FieldStartedAt, FinishedAt: FieldFinishedAt,
			TaskBranch: FieldTaskBranch, Result: FieldResult,
		},
		S: templateSections{
			Goal: SectionGoal, UserDecisions: SectionUserDecisions,
			ExpectedOutcome: SectionExpectedOutcome, AcceptanceCriteria: SectionAcceptanceCriteria,
			ThreatModel: SectionThreatModel, OutOfScope: SectionOutOfScope,
			Discussion: SectionDiscussion, Implementation: SectionImplementation,
			Summary: SectionSummary,
		},
	}
}

func renderTemplate(name string, data templateData) string {
	var out strings.Builder
	// The templates are embedded and parsed at init, so execution can only fail
	// on a programming error, which Must-style panicking surfaces immediately.
	if err := contractTemplates.ExecuteTemplate(&out, name, data); err != nil {
		panic(err)
	}
	return out.String()
}

// renderContract renders the card skeleton; language is the agent communication language recorded in the LANGUAGE field.
func renderContract(title, taskType, language, submitter string, request bool, size string, assessment *Assessment) string {
	data := newTemplateData(title, typeNames[taskType], language, nowStamp())
	data.Size = size
	if assessment != nil {
		data.HasAssessment = true
		data.Difficulty = assessment.Difficulty
		data.Risk = assessment.Risk
		data.Scale = assessment.Scale
	}
	data.Submitter = submitter
	if request {
		data.RequestDocument = requestDocument
	}
	return renderTemplate("contract.md.tmpl", data)
}

func smallTaskExtra() string {
	return renderTemplate("small_extra.md.tmpl", newTemplateData("", "", "", ""))
}

// renderImportedContract renders the card of an imported source. The title and
// the section bodies describe the source. The skeleton and section headings
// always come from this template.
func renderImportedContract(request ImportRequest, size string, includeSmallExtra bool) string {
	data := newTemplateData(request.Title, typeNames[request.Kind], request.Language, nowStamp())
	data.Size = size
	if request.Assessment != nil {
		data.HasAssessment = true
		data.Difficulty = request.Assessment.Difficulty
		data.Risk = request.Assessment.Risk
		data.Scale = request.Assessment.Scale
	}
	data.Submitter = request.Submitter
	data.Bodies = templateBodies{
		Goal:               request.Contract.Goal,
		UserDecisions:      request.Contract.UserDecisions,
		ExpectedOutcome:    request.Contract.ExpectedOutcome,
		AcceptanceCriteria: request.Contract.AcceptanceCriteria,
		ThreatModel:        request.Contract.ThreatModel,
		OutOfScope:         request.Contract.OutOfScope,
		Discussion:         request.Contract.Discussion,
	}
	template := renderTemplate("import.md.tmpl", data)
	// The contract always ends on a blank line, like the skeleton template, so
	// the optional small-task sections start after a separating empty line.
	text := strings.TrimRight(template, "\n") + "\n\n"
	if includeSmallExtra {
		text += smallTaskExtra()
	}
	return text
}
