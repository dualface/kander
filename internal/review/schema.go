package review

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
)

var schemaCommands = []string{"plan", "extend-plan", "assign", "disposition", "dispose", "interpret", "map-legacy", "advance", "close", "abandon"}

type schemaMeta struct {
	required    bool
	values      string
	textID      string
	description string
}

type schemaRow struct {
	name     string
	typeName string
	meta     schemaMeta
}

func schemaCommand(name string) bool {
	return slices.Contains(schemaCommands, name)
}

func schemaRoot(name string) (reflect.Type, bool) {
	switch name {
	case "plan":
		return reflect.TypeFor[board.ReviewPlan](), true
	case "extend-plan":
		return reflect.TypeFor[board.ReviewPlanExtension](), true
	case "interpret":
		return reflect.TypeFor[board.ReviewInterpretation](), true
	case "map-legacy":
		return reflect.TypeFor[board.LegacyFindingMap](), true
	case "assign":
		return reflect.TypeFor[board.ReviewAssignment](), true
	case "disposition":
		return reflect.TypeFor[board.ReviewDisposition](), true
	case "dispose":
		return reflect.TypeFor[[]disposeItem](), true
	case "advance":
		return reflect.TypeFor[board.ReviewBatchAdvance](), true
	case "close":
		return reflect.TypeFor[board.ReviewCloseRequest](), true
	case "abandon":
		return reflect.TypeFor[board.ReviewAbandonRequest](), true
	default:
		return nil, false
	}
}

func EvidenceSchemaDocument(name string) (command.SchemaDocument, error) {
	root, ok := schemaRoot(name)
	docs, documented := evidenceSchemaDocs()[name]
	if !ok || !documented {
		return command.SchemaDocument{}, archiveError("no schema for " + name)
	}
	rootType, rows, err := schemaRows(root, docs)
	if err != nil {
		return command.SchemaDocument{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "command: %s\n", name)
	fields := make([]command.SchemaField, 0, len(rows))
	for _, row := range rows {
		textDesc := row.meta.description
		enDesc := row.meta.description
		if row.meta.textID != "" {
			textDesc = config.Text(row.meta.textID)
			enDesc = i18n.Text("en", row.meta.textID)
			if textDesc == "" || textDesc == row.meta.textID || enDesc == "" || enDesc == row.meta.textID {
				return command.SchemaDocument{}, newGate(2, "review.schema.missing", row.name)
			}
		} else if strings.TrimSpace(textDesc) == "" {
			return command.SchemaDocument{}, newGate(2, "review.schema.missing", row.name)
		}
		required := "no"
		if row.meta.required {
			required = "yes"
		}
		fmt.Fprintf(&b, "\nfield: %s\nrequired: %s\ntype: %s\n", row.name, required, row.typeName)
		if row.meta.values != "" {
			fmt.Fprintf(&b, "values: %s\n", row.meta.values)
		}
		fmt.Fprintf(&b, "description: %s\n", textDesc)
		fields = append(fields, command.SchemaField{
			Name:        row.name,
			Type:        row.typeName,
			Required:    row.meta.required,
			Values:      command.ParseSchemaValues(row.meta.values),
			Description: enDesc,
		})
	}
	return command.SchemaDocument{
		SchemaVersion: command.SchemaVersion,
		Command:       name,
		RootType:      rootType,
		Fields:        fields,
		Schema:        b.String(),
	}, nil
}

func ReviewRootSchemaDocument() (command.MultiSchemaDocument, error) {
	reqDoc, err := command.BuildSchema("review", reflect.TypeFor[map[string]string](), map[string]command.SchemaFieldMeta{
		"<key>": {Required: true, Values: []string{"required", "N/A"}, Description: "Review requirement for each role key (PMQA or Security)."},
	})
	if err != nil {
		return command.MultiSchemaDocument{}, err
	}
	advDoc, err := command.BuildSchema("review", reflect.TypeFor[board.ReviewAdvance](), map[string]command.SchemaFieldMeta{
		"previous_target": {Required: true, Description: "Full 40-character SHA of the previous batch target commit."},
		"target":          {Required: true, Description: "Full 40-character SHA of the new target commit being reviewed."},
		"reason":          {Required: true, Description: "Explanation for advancing the batch target."},
		"deliveries":      {Required: true, Description: "Map from commit SHA in previous_target..target to attributing member task ID."},
		"foreign_commits": {Description: "Optional map from non-delivery commit SHA in previous_target..target to justification."},
	})
	if err != nil {
		return command.MultiSchemaDocument{}, err
	}
	return command.MultiSchemaDocument{
		SchemaVersion: command.SchemaVersion,
		Command:       "review",
		Inputs: map[string]command.SchemaDocument{
			"requirements_file": reqDoc,
			"advance_file":      advDoc,
		},
	}, nil
}

func printEvidenceSchema(name string) int {
	doc, err := EvidenceSchemaDocument(name)
	if err != nil {
		return dispositionFailure(err)
	}
	if command.JSON() {
		return command.Result(doc)
	}
	fmt.Print(doc.Schema)
	return 0
}

func printReviewRootSchema() int {
	doc, err := ReviewRootSchemaDocument()
	if err != nil {
		return dispositionFailure(err)
	}
	return command.PrintMultiSchema(doc)
}

func evidenceSchema(name string) (string, error) {
	doc, err := EvidenceSchemaDocument(name)
	if err != nil {
		return "", err
	}
	return doc.Schema, nil
}

func schemaRows(root reflect.Type, docs map[string]schemaMeta) (string, []schemaRow, error) {
	rootType, walked := command.WalkSchema(root)
	rows := make([]schemaRow, 0, len(walked))
	seen := map[string]bool{}
	for _, w := range walked {
		seen[w.Name] = true
		meta, ok := docs[w.Name]
		if !ok {
			return "", nil, newGate(2, "review.schema.missing", w.Name)
		}
		rows = append(rows, schemaRow{name: w.Name, typeName: w.TypeName, meta: meta})
	}
	for name := range docs {
		if !seen[name] {
			return "", nil, newGate(2, "review.schema.missing", name)
		}
	}
	return rootType, rows, nil
}
