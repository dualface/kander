package command_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
)

type embeddedRef struct {
	RunID     string `json:"run_id"`
	FindingID string `json:"finding_id"`
}

type samplePayload struct {
	embeddedRef
	At      time.Time       `json:"at"`
	Data    json.RawMessage `json:"data,omitempty"`
	Entries []struct {
		Key string `json:"key"`
	} `json:"entries"`
}

func TestBuildSchemaHandlesEmbeddedTimeAndRawMessage(t *testing.T) {
	doc, err := command.BuildSchema("sample", reflect.TypeFor[samplePayload](), map[string]command.SchemaFieldMeta{
		"run_id":        {Required: true, Description: "Run ID."},
		"finding_id":    {Required: true, Description: "Finding ID."},
		"at":            {Required: true, Description: "Timestamp."},
		"data":          {Description: "Raw JSON payload."},
		"entries":       {Description: "Entry list."},
		"entries[].key": {Required: true, Description: "Entry key."},
	})
	if err != nil {
		t.Fatalf("BuildSchema: %v", err)
	}
	if doc.SchemaVersion != command.SchemaVersion || doc.RootType != "object" || len(doc.Fields) != 6 {
		t.Fatalf("unexpected doc: %+v", doc)
	}
	types := map[string]string{}
	for _, f := range doc.Fields {
		types[f.Name] = f.Type
	}
	if types["run_id"] != "string" || types["finding_id"] != "string" || types["at"] != "string" || types["data"] != "any" || types["entries"] != "array of object" || types["entries[].key"] != "string" {
		t.Fatalf("unexpected field types: %v", types)
	}
}

func TestBuildSchemaHandlesTopLevelSliceAndMap(t *testing.T) {
	type item struct {
		ID string `json:"id"`
	}
	sliceDoc, err := command.BuildSchema("slice-cmd", reflect.TypeFor[[]item](), map[string]command.SchemaFieldMeta{
		"[].id": {Required: true, Description: "Item identifier."},
	})
	if err != nil {
		t.Fatalf("slice BuildSchema: %v", err)
	}
	if sliceDoc.RootType != "array" || len(sliceDoc.Fields) != 1 || sliceDoc.Fields[0].Name != "[].id" {
		t.Fatalf("unexpected slice doc: %+v", sliceDoc)
	}

	mapDoc, err := command.BuildSchema("map-cmd", reflect.TypeFor[map[string]string](), map[string]command.SchemaFieldMeta{
		"<key>": {Required: true, Values: []string{"required", "N/A"}, Description: "Role requirement."},
	})
	if err != nil {
		t.Fatalf("map BuildSchema: %v", err)
	}
	if mapDoc.RootType != "map" || len(mapDoc.Fields) != 1 || mapDoc.Fields[0].Name != "<key>" || mapDoc.Fields[0].Type != "string" {
		t.Fatalf("unexpected map doc: %+v", mapDoc)
	}
}

func TestBuildSchemaLeavesOutHiddenFields(t *testing.T) {
	type nested struct {
		ID string `json:"id"`
	}
	type stored struct {
		Retired *nested `json:"retired,omitempty" schema:"-"`
		Name    string  `json:"name"`
	}
	doc, err := command.BuildSchema("stored", reflect.TypeFor[stored](), map[string]command.SchemaFieldMeta{"name": {Description: "Name."}})
	if err != nil || len(doc.Fields) != 1 || doc.Fields[0].Name != "name" {
		t.Fatalf("hidden field listed: %+v %v", doc, err)
	}
}

func TestBuildSchemaRejectsMissingAndExtraFields(t *testing.T) {
	type small struct {
		Name string `json:"name"`
	}
	if _, err := command.BuildSchema("small", reflect.TypeFor[small](), map[string]command.SchemaFieldMeta{}); err == nil || !strings.Contains(err.Error(), "undocumented") {
		t.Fatalf("expected undocumented error, got %v", err)
	}
	if _, err := command.BuildSchema("small", reflect.TypeFor[small](), map[string]command.SchemaFieldMeta{
		"name":  {Description: "Name."},
		"extra": {Description: "Extra."},
	}); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Fatalf("expected extra field error, got %v", err)
	}
}

func TestSchemaUsageRejectsConflictsAndAllowsGlobalAndExplicitFlags(t *testing.T) {
	var schema bool
	var action, other string
	c := &cobra.Command{
		Use: "probe",
		Args: func(c *cobra.Command, args []string) error {
			if schema {
				return command.SchemaUsage(c, args, "action")
			}
			return nil
		},
		PreRunE: func(c *cobra.Command, args []string) error {
			if schema {
				return command.SchemaUsage(c, args, "action")
			}
			return nil
		},
		RunE: func(*cobra.Command, []string) error { return nil },
	}
	c.Flags().BoolVar(&schema, "schema", false, "")
	c.Flags().StringVar(&action, "action", "", "")
	c.Flags().StringVar(&other, "other", "", "")

	if code, _, stderr := run(c, "--schema", "--json", "--action", "apply"); code != 0 {
		t.Fatalf("allowed flags failed: code=%d stderr=%q", code, stderr)
	}
	if code, _, _ := run(c, "--schema", "extra"); code != 2 {
		t.Fatalf("positional with --schema: code=%d, want 2", code)
	}
	if code, _, _ := run(c, "--schema", "--other", "x"); code != 2 {
		t.Fatalf("conflicting flag with --schema: code=%d, want 2", code)
	}
}
