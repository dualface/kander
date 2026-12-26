package command_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
)

func TestReadInputStdinSingleReadCachedAndReset(t *testing.T) {
	restore := command.SetStdin(strings.NewReader(`{"ok":true}`))
	defer restore()

	var first, second []byte
	var consumedBefore, consumedAfter bool
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		consumedBefore = command.StdinConsumed()
		var err error
		if first, err = command.ReadInput("-", command.MaxJSONInputBytes); err != nil {
			return err
		}
		consumedAfter = command.StdinConsumed()
		if second, err = command.ReadInput("-", command.MaxSmallJSONInputBytes); err != nil {
			return err
		}
		return nil
	}}
	code, _, stderr := run(c)
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if consumedBefore || !consumedAfter {
		t.Fatalf("consumedBefore=%v consumedAfter=%v", consumedBefore, consumedAfter)
	}
	if string(first) != `{"ok":true}` || string(second) != `{"ok":true}` {
		t.Fatalf("first=%q second=%q", first, second)
	}
	if command.StdinConsumed() {
		t.Fatal("stdinConsumed was not reset after Execute")
	}

	restore2 := command.SetStdin(strings.NewReader("second-run"))
	defer restore2()
	var next []byte
	c2 := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		var err error
		next, err = command.ReadInput("-", command.MaxJSONInputBytes)
		return err
	}}
	if code, _, stderr := run(c2); code != 0 || string(next) != "second-run" {
		t.Fatalf("second run: code=%d next=%q stderr=%q", code, next, stderr)
	}
}

func TestReadInputSizeLimits(t *testing.T) {
	oversized := bytes.Repeat([]byte("a"), 16)
	restore := command.SetStdin(bytes.NewReader(oversized))
	defer restore()

	var err1, err2 error
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		_, err1 = command.ReadInput("-", 8)
		_, err2 = command.ReadInput("-", 32)
		return nil
	}}
	if code, _, stderr := run(c); code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if !errors.Is(err1, command.ErrInputTooLarge) || !errors.Is(err2, command.ErrInputTooLarge) {
		t.Fatalf("err1=%v err2=%v", err1, err2)
	}

	file := filepath.Join(t.TempDir(), "big.txt")
	if err := os.WriteFile(file, oversized, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := command.ReadInput(file, 8); !errors.Is(err, command.ErrInputTooLarge) {
		t.Fatalf("file limit err=%v", err)
	}
	if data, err := command.ReadInput(file, 16); err != nil || !bytes.Equal(data, oversized) {
		t.Fatalf("exact limit data=%q err=%v", data, err)
	}
}

func TestValidateSingleStdin(t *testing.T) {
	if err := command.ValidateSingleStdin("", "/tmp/a.json"); err != nil {
		t.Fatalf("zero stdin: %v", err)
	}
	if err := command.ValidateSingleStdin("-", "/tmp/a.json"); err != nil {
		t.Fatalf("one stdin: %v", err)
	}
	err := command.ValidateSingleStdin("-", "-")
	var usage *command.UsageError
	if !errors.As(err, &usage) {
		t.Fatalf("expected UsageError, got %T %v", err, err)
	}
}

func TestReadNoSymlinkInput(t *testing.T) {
	restore := command.SetStdin(strings.NewReader("from-stdin"))
	defer restore()
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		data, err := command.ReadNoSymlinkInput("-", 64)
		if err != nil || string(data) != "from-stdin" {
			t.Fatalf("stdin data=%q err=%v", data, err)
		}
		return nil
	}}
	if code, _, stderr := run(c); code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}

	if runtime.GOOS == "windows" {
		return
	}
	dir := t.TempDir()
	realFile := filepath.Join(dir, "real.txt")
	linkFile := filepath.Join(dir, "link.txt")
	if err := os.WriteFile(realFile, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realFile, linkFile); err != nil {
		t.Fatal(err)
	}
	if _, err := command.ReadNoSymlinkInput(linkFile, 64); !errors.Is(err, command.ErrInputSymlink) {
		t.Fatalf("expected ErrInputSymlink, got %v", err)
	}
}

func TestRequireProjectMultipleUnlessFlags(t *testing.T) {
	makeCmd := func() *cobra.Command {
		var project string
		var allProjects bool
		c := command.RequireProject(&cobra.Command{Use: "events", RunE: func(*cobra.Command, []string) error { return nil }}, "project", "all-projects")
		c.Flags().StringVar(&project, "project", "", "")
		c.Flags().BoolVar(&allProjects, "all-projects", false, "")
		return c
	}

	cases := []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"--all-projects=false"}, true},
		{[]string{"--all-projects"}, false},
		{[]string{"--project", "demo"}, false},
		{[]string{"--project", "demo", "--all-projects=false"}, false},
	}
	for _, tc := range cases {
		c := makeCmd()
		if err := c.ParseFlags(tc.args); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if got := command.ProjectRequired(c); got != tc.want {
			t.Errorf("%v: ProjectRequired=%v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestScanJSONDoesNotMisreadValueFlagArgument(t *testing.T) {
	makeShow := func() *cobra.Command {
		var doc string
		c := &cobra.Command{Use: "show", Args: command.Args(1, 1), RunE: func(*cobra.Command, []string) error { return nil }}
		c.Flags().StringVar(&doc, "document", "", "")
		return c
	}

	code, stdout, stderr := run(makeShow(), "--document", "--json")
	if code != 2 || stdout != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if strings.HasPrefix(strings.TrimSpace(stderr), "{") {
		t.Fatalf("value argument --json falsely enabled JSON mode: %q", stderr)
	}

	code, stdout, stderr = run(makeShow(), "--document", "--json", "--json")
	if code != 2 || stdout != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if got := object(t, stderr)["error"].(map[string]any); got["code"] != command.CodeUsage {
		t.Fatalf("expected JSON usage error, got %v", got)
	}
}

func TestScanJSONDefersOtherFlagValidationAndPreservesBoolContract(t *testing.T) {
	makeGC := func() *cobra.Command {
		var yes bool
		var data string
		c := &cobra.Command{Use: "gc", RunE: func(*cobra.Command, []string) error { return nil }}
		c.Flags().BoolVar(&yes, "yes", false, "")
		c.Flags().StringVar(&data, "data", "", "")
		return c
	}

	for _, args := range [][]string{
		{"--yes=maybe", "--json"},
		{"--json", "--yes=maybe"},
		{"--help=maybe", "--json"},
		{"--data", "/tmp/d", "--yes=maybe", "--json"},
	} {
		code, stdout, stderr := run(makeGC(), args...)
		if code != 2 || stdout != "" {
			t.Fatalf("%v: code=%d stdout=%q stderr=%q", args, code, stdout, stderr)
		}
		if got := object(t, stderr)["error"].(map[string]any); got["code"] != command.CodeUsage {
			t.Fatalf("%v: expected JSON usage error, got %v", args, got)
		}
	}

	for _, args := range [][]string{
		{"--yes=maybe", "--json=false"},
		{"--json", "--yes=maybe", "--json=false"},
		{"--json=maybe"},
	} {
		code, stdout, stderr := run(makeGC(), args...)
		if code != 2 || stdout != "" {
			t.Fatalf("%v: code=%d stdout=%q stderr=%q", args, code, stdout, stderr)
		}
		if strings.HasPrefix(strings.TrimSpace(stderr), "{") {
			t.Fatalf("%v: expected plain text usage error, got JSON %q", args, stderr)
		}
	}
}

func TestWriteResultMergesExistingNoticesWithoutDuplicateKeys(t *testing.T) {
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		command.Notify("extra", "second remark")
		return command.Exit(command.Result(map[string]any{
			"ok":      true,
			"notices": []command.Notice{{Code: "existing", Message: "first remark"}},
		}))
	}}
	code, stdout, stderr := run(c, "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if strings.Count(stdout, `"notices"`) != 1 {
		t.Fatalf("duplicate notices key in %q", stdout)
	}
	var decoded struct {
		OK      bool             `json:"ok"`
		Notices []command.Notice `json:"notices"`
	}
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatalf("unmarshal %q: %v", stdout, err)
	}
	if !decoded.OK || len(decoded.Notices) != 2 || decoded.Notices[0].Code != "existing" || decoded.Notices[1].Code != "extra" {
		t.Fatalf("unexpected decoded: %+v", decoded)
	}
}

func TestReportHonorsFailureStatusInTextMode(t *testing.T) {
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		return command.Interactive("needs a terminal")
	}}
	code, stdout, stderr := run(c)
	if code != 2 || stdout != "" || stderr != "kander: needs a terminal\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}
