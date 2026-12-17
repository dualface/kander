package issue

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestIssueResultSchemasCompleteAndActionSelection(t *testing.T) {
	multi, err := IssueResultSchemaDocument()
	testassert.NoErr(t, err)
	testassert.Eq(t, len(multi.Inputs), 2)

	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(nil), "result", "--schema", "--json")
	})
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
	testassert.Eq(t, stderr, "")
	var gotMulti command.MultiSchemaDocument
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &gotMulti))
	testassert.Eq(t, gotMulti.Command, "issue result")
	testassert.Eq(t, len(gotMulti.Inputs), 2)

	for _, action := range []string{"apply", "decide"} {
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewCommand(nil), "result", "--action", action, "--schema", "--json")
		})
		testassert.Eq(t, code, 0, "%s stderr=%q", action, stderr)
		var got command.SchemaDocument
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &got))
		testassert.Eq(t, got.Command, "issue result")
		testassert.True(t, len(got.Fields) > 0, "empty fields for %s", action)
	}

	for _, bad := range []string{"start", "inspect"} {
		code, _, _ := commandtest.Capture(func() int {
			return commandtest.Run(NewCommand(nil), "result", "--action", bad, "--schema")
		})
		testassert.Eq(t, code, 2, "expected exit 2 for --action %s --schema", bad)
	}
}

func TestReadResultFileDistinguishesSizeAndUTF8AndReadsStdin(t *testing.T) {
	restoreOK := command.SetStdin(strings.NewReader(`{"token":"t"}`))
	defer restoreOK()
	c1 := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		data, err := readResultFile("-")
		testassert.NoErr(t, err)
		testassert.Eq(t, string(data), `{"token":"t"}`)
		return nil
	}}
	code, _, _ := commandtest.Capture(func() int { return commandtest.Run(c1) })
	testassert.Eq(t, code, 0)

	restoreBig := command.SetStdin(bytes.NewReader(bytes.Repeat([]byte("a"), int(command.MaxSmallJSONInputBytes)+1)))
	defer restoreBig()
	var bigErr error
	c2 := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		_, bigErr = readResultFile("-")
		return nil
	}}
	commandtest.Capture(func() int { return commandtest.Run(c2) })
	testassert.True(t, bigErr != nil && strings.Contains(bigErr.Error(), "64 KiB"), "expected 64 KiB error, got %v", bigErr)

	restoreUTF8 := command.SetStdin(bytes.NewReader([]byte{0xff, 0xfe, 0xfd}))
	defer restoreUTF8()
	var utf8Err error
	c3 := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		_, utf8Err = readResultFile("-")
		return nil
	}}
	commandtest.Capture(func() int { return commandtest.Run(c3) })
	testassert.True(t, utf8Err != nil && strings.Contains(utf8Err.Error(), "UTF-8"), "expected UTF-8 error, got %v", utf8Err)
}
