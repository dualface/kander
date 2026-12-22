package review

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestAllReviewSchemasCompleteAndWorkWithoutConfig(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing-config.json"))

	rootDoc, err := ReviewRootSchemaDocument()
	testassert.NoErr(t, err)
	testassert.Eq(t, len(rootDoc.Inputs), 2)

	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--schema", "--json")
	})
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
	testassert.Eq(t, stderr, "")
	var gotRoot command.MultiSchemaDocument
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &gotRoot))
	testassert.Eq(t, gotRoot.SchemaVersion, command.SchemaVersion)
	testassert.Eq(t, gotRoot.Command, "review")
	testassert.Eq(t, gotRoot.Inputs["requirements_file"].RootType, "map")
	testassert.Eq(t, gotRoot.Inputs["advance_file"].RootType, "object")

	code, _, _ = commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--schema", "--task", "20261217-sample-task")
	})
	testassert.Eq(t, code, 2)

	for _, name := range schemaCommands {
		t.Run(name, func(t *testing.T) {
			doc, err := EvidenceSchemaDocument(name)
			testassert.NoErr(t, err)
			rootType := "object"
			if name == "dispose" {
				rootType = "array"
			}
			testassert.Eq(t, doc.RootType, rootType)
			testassert.True(t, len(doc.Fields) > 0, "empty fields")
			testassert.True(t, strings.HasPrefix(doc.Schema, "command: "+name+"\n"), "text header")

			code, stdout, stderr := commandtest.Capture(func() int {
				return commandtest.Run(NewCommand(), name, "--schema", "--json")
			})
			testassert.Eq(t, code, 0, "stderr=%q", stderr)
			testassert.Eq(t, stderr, "")
			var got command.SchemaDocument
			testassert.NoErr(t, json.Unmarshal([]byte(stdout), &got))
			testassert.Eq(t, got.SchemaVersion, command.SchemaVersion)
			testassert.Eq(t, got.Command, name)
			testassert.Eq(t, len(got.Fields), len(doc.Fields))
			testassert.True(t, strings.HasPrefix(got.Schema, "command: "+name+"\n"), "missing schema text")
		})
	}
}

func TestReviewRejectsDuplicateStdinInPreRunE(t *testing.T) {
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--task", "20261217-sample-task", "--batch-id", "b1", "--requirements-file", "-", "--advance-file", "-", "/abs/repo", "base", "commit", "PMQA", "goal")
	})
	testassert.Eq(t, code, 2, "stderr=%q", stderr)
}

func TestReviewArchiveJSONReadsCachedStdinFiveTimes(t *testing.T) {
	restore := command.SetStdin(strings.NewReader(`{"PMQA":"required","Security":"required"}`))
	defer restore()

	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		for range 5 {
			req := map[string]string{}
			if err := readArchiveJSON("-", &req); err != nil {
				return err
			}
			if req["PMQA"] != "required" || req["Security"] != "required" {
				t.Fatalf("unexpected requirements: %v", req)
			}
		}
		return nil
	}}
	code, _, stderr := commandtest.Capture(func() int { return commandtest.Run(c) })
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
}
