package issue

import (
	"fmt"
	"io"
	"reflect"

	"github.com/dualface/kander/v2/internal/command"
)

func IssueResultActionSchemaDocument(action string) (command.SchemaDocument, error) {
	switch action {
	case "apply":
		return command.BuildSchema("issue result", reflect.TypeFor[ResultProposal](), map[string]command.SchemaFieldMeta{
			"checks":                {Required: true, Description: "Verification commands and canonical outcomes supporting the assessment."},
			"checks[].command":      {Required: true, Description: "Verification command line that was evaluated."},
			"checks[].status":       {Required: true, Values: []string{"passed", "failed", "not-run", "na"}, Description: "Canonical verification outcome for the command."},
			"token":                 {Required: true, Description: "Inspection token returned by kander issue result --action inspect."},
			"outcomes":              {Required: true, Values: []string{"met", "unmet", "unknown"}, Description: "Per-criterion outcome list matching top-level acceptance criteria in inspection order."},
			"body":                  {Required: true, Description: "Draft comment body to post on the GitHub issue."},
			"equivalent_comment_id": {Description: "Existing GitHub comment ID that already conveys the equivalent result, or 0."},
			"fully_resolved":        {Description: "True when every acceptance criterion is met and the issue can be closed."},
			"resolution_evidence":   {Description: "Factual evidence justifying full resolution when fully_resolved is true."},
		})
	case "decide":
		return command.BuildSchema("issue result", reflect.TypeFor[ResultDecision](), map[string]command.SchemaFieldMeta{
			"token":          {Required: true, Description: "Inspection token returned by kander issue result --action inspect."},
			"version":        {Required: true, Description: "Proposal version string returned by kander issue result --action apply."},
			"decision":       {Required: true, Values: []string{"approve", "reject", "edit"}, Description: "User decision on publishing the proposed issue result."},
			"user_reference": {Required: true, Description: "Citation of the user's explicit authorization or decision."},
			"reconsider":     {Description: "True to request re-evaluation of the issue result proposal."},
		})
	default:
		return command.SchemaDocument{}, fmt.Errorf("unknown issue result schema action %q", action)
	}
}

func IssueResultSchemaDocument() (command.MultiSchemaDocument, error) {
	applyDoc, err := IssueResultActionSchemaDocument("apply")
	if err != nil {
		return command.MultiSchemaDocument{}, err
	}
	decideDoc, err := IssueResultActionSchemaDocument("decide")
	if err != nil {
		return command.MultiSchemaDocument{}, err
	}
	return command.MultiSchemaDocument{
		SchemaVersion: command.SchemaVersion,
		Command:       "issue result",
		Inputs: map[string]command.SchemaDocument{
			"apply":  applyDoc,
			"decide": decideDoc,
		},
	}, nil
}

func printIssueResultActionSchema(action string, stdout io.Writer) int {
	doc, err := IssueResultActionSchemaDocument(action)
	if err != nil {
		return command.Fail(err)
	}
	if command.JSON() {
		return command.Result(doc)
	}
	fmt.Fprint(stdout, command.RenderSchemaText(doc))
	return 0
}

func printIssueResultSchema(stdout io.Writer) int {
	doc, err := IssueResultSchemaDocument()
	if err != nil {
		return command.Fail(err)
	}
	if command.JSON() {
		return command.Result(doc)
	}
	fmt.Fprint(stdout, command.RenderMultiSchemaText(doc))
	return 0
}
