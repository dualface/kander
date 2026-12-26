package remote

import (
	"fmt"
	"reflect"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
)

type residualRecordFile struct {
	Items []api.ResidualInput `json:"items"`
}

func RemoteSchemaDocument(name string) (command.SchemaDocument, error) {
	switch name {
	case "decision record":
		return command.BuildSchema(name, reflect.TypeFor[api.DecisionInput](), map[string]command.SchemaFieldMeta{
			"question":                 {Required: true, Description: "Question or decision prompt resolved by this record."},
			"options":                  {Required: false, Description: "Candidate options presented before the decision was made."},
			"options[].key":            {Required: true, Description: "Short option identifier (for example A, B, or a slug)."},
			"options[].label":          {Required: true, Description: "Human-readable label describing the option."},
			"answer":                   {Required: true, Description: "Recorded answer or decision conclusion."},
			"recorded_by":              {Required: false, Description: "Author who recorded the decision; defaults to Git user.name when omitted."},
			"channel":                  {Required: false, Description: "Channel through which the decision was obtained (for example cli, chat, or review)."},
			"authorization":            {Required: false, Description: "Standing authorization basis required for leader decisions."},
			"authorization.granted_by": {Required: true, Description: "Principal who granted the leader authorization."},
			"authorization.wording":    {Required: true, Description: "Exact wording of the authorization scope."},
			"authorization.date":       {Required: true, Description: "Date the authorization was granted."},
		})
	case "residual record":
		return command.BuildSchema(name, reflect.TypeFor[residualRecordFile](), map[string]command.SchemaFieldMeta{
			"items":            {Required: true, Description: "Non-empty list of unresolved items to record on the task card."},
			"items[].category": {Required: true, Values: []string{"verification-gap", "environment", "known-defect", "tradeoff", "scope", "follow-up"}, Description: "Residual ledger category classifying the item."},
			"items[].text":     {Required: true, Description: "Concise statement of the unresolved item (at most 4096 bytes)."},
			"items[].impact":   {Required: false, Description: "Impact of leaving the item unresolved (at most 2048 bytes)."},
			"items[].reason":   {Required: false, Description: "Reason the item was not resolved in this card (at most 2048 bytes)."},
			"items[].evidence": {Required: false, Description: "Command log, artifact path, or factual basis supporting the item (at most 2048 bytes)."},
			"items[].hint":     {Required: false, Description: "Executing agent's suggested triage action (at most 2048 bytes)."},
		})
	case "residual triage":
		return command.BuildSchema(name, reflect.TypeFor[[]api.ResidualTriageInput](), map[string]command.SchemaFieldMeta{
			"[].item_id":  {Required: true, Description: "Residual ledger item ID (<task-id>.<number>)."},
			"[].state":    {Required: true, Values: []string{"open", "covered", "batched", "no-action", "carded", "duplicate"}, Description: "Target triage state for the item."},
			"[].ref":      {Required: false, Description: "Reference required by covered/carded (task ID), batched (label), or duplicate (item ID); forbidden for open/no-action."},
			"[].reason":   {Required: false, Description: "Explanation for the triage decision; required for no-action."},
			"[].evidence": {Required: false, Description: "Supporting evidence or verification reference for the triage record."},
		})
	default:
		return command.SchemaDocument{}, fmt.Errorf("unknown schema %q", name)
	}
}

func printRemoteSchema(name string) int {
	doc, err := RemoteSchemaDocument(name)
	if err != nil {
		return command.Fail(err)
	}
	return command.PrintSchema(doc)
}
