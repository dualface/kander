package main

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/rules"
)

const sampleTask = "20261118-sample-task"

var groups = map[string]bool{"agent": true, "decision": true, "event": true, "hook": true, "host": true, "issue": true, "order": true, "project": true, "project policy": true, "residual": true, "server": true, "service": true, "service install": true, "service uninstall": true, "terminal": true}

type leafCommand struct {
	*cobra.Command
	path string
}

func commandLeaves(root *cobra.Command) []leafCommand {
	var leaves []leafCommand
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, child := range c.Commands() {
			if child.Name() == "help" {
				continue
			}

			path := strings.TrimPrefix(child.CommandPath(), "kander ")
			if child.Runnable() && !groups[path] && !child.DisableFlagParsing {
				leaves = append(leaves, leafCommand{child, path})
			}
			walk(child)
		}
	}
	walk(root)
	sort.Slice(leaves, func(i, j int) bool { return leaves[i].path < leaves[j].path })
	return leaves
}

var samplePositionals = map[string][]string{
	"agent check":              {"claude"},
	"agent list":               {},
	"agent migrate":            {},
	"agent show":               {"claude"},
	"assign":                   {sampleTask, "Example User"},
	"check":                    {},
	"check delivery":           {},
	"check overlap":            {},
	"config":                   {},
	"confirm":                  {sampleTask},
	"decision list":            {sampleTask},
	"decision mode":            {sampleTask, "leader"},
	"decision record":          {sampleTask},
	"deliver":                  {sampleTask},
	"dismiss":                  {sampleTask},
	"doctor":                   {},
	"event list":               {},
	"event tail":               {},
	"guard-write":              {"main.go"},
	"gc":                       {},
	"hook check":               {},
	"hook deliveries":          {},
	"hook list":                {},
	"hook reload":              {},
	"hook replay":              {"myhook"},
	"hook retry":               {"--dead"},
	"hook show":                {"myhook"},
	"hook test":                {"myhook"},
	"init":                     {},
	"install":                  {},
	"issue import":             {"42"},
	"issue list":               {},
	"issue repo":               {},
	"issue result":             {"42"},
	"issue show":               {"42"},
	"issue triage":             {"42"},
	"list":                     {},
	"migrate":                  {},
	"move":                     {sampleTask, "working"},
	"new":                      {"chore", "slug", "A", "title"},
	"next":                     {sampleTask},
	"notify":                   {sampleTask},
	"pick":                     {sampleTask},
	"host forget":              {"http://127.0.0.1:17881"},
	"host list":                {},
	"host retirement":          {},
	"order cancel":             {"so-0123456789abcdef"},
	"order show":               {"so-0123456789abcdef"},
	"project policy init":      {},
	"project policy set":       {"git.branch_mode", "main-only"},
	"project policy show":      {},
	"project list":             {},
	"project show":             {},
	"project rename":           {"tennis"},
	"project rebind":           {},
	"project set-server":       {"http://127.0.0.1:7878"},
	"request":                  {sampleTask, "note", "please"},
	"residual list":            {},
	"residual record":          {sampleTask},
	"residual show":            {sampleTask + ".001"},
	"residual triage":          {},
	"request answer":           {sampleTask, "request-1", "done", "noted"},
	"request list":             {sampleTask},
	"request show":             {sampleTask, "request-1"},
	"resume":                   {sampleTask},
	"review":                   {"/abs/repo", "base", "commit", "PMQA", "goal"},
	"review abandon":           {"/abs/repo", "/abs/abandon.json"},
	"review advance":           {"/abs/repo", "/abs/advance.json"},
	"review aggregate":         {"/abs/repo", "batch-1"},
	"review assign":            {"/abs/repo", "/abs/assign.json"},
	"review close":             {"/abs/repo", "/abs/close.json"},
	"review confirm":           {"/abs/repo", "publication-1", sampleTask},
	"review disposition":       {"/abs/repo", "/abs/record.json", "3"},
	"review extend-plan":       {"/abs/repo", "/abs/extension.json"},
	"review dispose":           {"/abs/repo", "run-1"},
	"review open":              {"/abs/repo", sampleTask},
	"review finish":            {"/abs/repo", "batch-1"},
	"review interpret":         {"/abs/repo", "/abs/interpretation.json"},
	"review map-legacy":        {"/abs/repo", "/abs/map.json"},
	"review plan":              {"/abs/repo", "/abs/plan.json"},
	"review progress":          {"/abs/repo", sampleTask},
	"review publication":       {"/abs/repo", "publication-1"},
	"review skip":              {"/abs/repo", sampleTask},
	"server export":            {},
	"server gc":                {},
	"server import":            {},
	"server maintain":          {},
	"server retirement":        {},
	"server restart":           {},
	"server start":             {},
	"server status":            {},
	"server stop":              {},
	"service install server":   {},
	"service install worker":   {},
	"service msix-startup":     {},
	"service msix-supervise":   {},
	"service run":              {"worker"},
	"service status":           {},
	"service uninstall server": {},
	"service uninstall worker": {},
	"show":                     {sampleTask},
	"start":                    {sampleTask},
	"start plan":               {sampleTask},
	"start authorize":          {sampleTask},
	"start revoke":             {"sa-1"},
	"start recover":            {sampleTask},
	"start report":             {sampleTask},
	"start status":             {sampleTask},
	"subscribe":                {},
	"terminal list":            {},
	"terminal test":            {"herdr"},
	"uninstall":                {},
	"update":                   {sampleTask},
	"version":                  {},
	"web":                      {},
	"worker":                   {},
}

var sampleValues = map[string]string{
	"retry-attempt": "attempt1", "remote": "https://example.invalid/app.git",
	"by": "alice", "confirm": "digest", "candidate": strings.Repeat("a", 40), "verification": "passed", "via": strings.Repeat("b", 40), "via-commit": strings.Repeat("c", 40),
	"action": "inspect", "advance-file": "advance.json", "advance-reason": "fix", "role": "PMQA=required", "section": "GOAL", "allow-host": "box.example.ts.net", "after-seq": "1", "agent": "claude", "assignee": "alice", "base": "abc123", "basis": "PMQA=verified", "batch-id": "batch-1", "before-seq": "2",
	"card": sampleTask, "category": "environment", "commit": "HEAD", "contract-decision-file": "decision.md", "cursor": "opaque", "data": "/tmp/data", "decision": "ref-1",
	"delivery-commit": "abc123", "description-file": "description.md", "difficulty": "standard", "disposition": "reviews/a.json", "document": "plan.md",
	"duplicate-of": sampleTask, "event-file": "event.json", "event-id": "ep-1:1", "expect-created-at": "2026-12-01T10:00:00Z", "expect-revision": "3",
	"file": "input.md", "from": "/tmp/board", "head": "HEAD", "heartbeat": "5", "hook": "myhook", "host": "build-b", "label": "bug",
	"language": "en", "launcher": "herdr", "limit": "5", "listen": "127.0.0.1:7878", "log-keep": "64MiB", "message": "hello",
	"message-file": "message.md", "older-than": "7d", "operation-id": "operation-1", "order": "desc", "out": "/tmp/out", "owner": "codex", "pane": "pane-1", "prev-state": "todo", "previous-run-id": "run-0",
	"project": "demo", "reason": "because", "refresh": "2", "git-remote": "https://example.com/r.git", "renew": "10s",
	"repo": "github.com/owner/repo", "requirement-decision": "PMQA=decision-1", "requirements-file": "requirements.json", "result": "completed", "risk": "low", "run-id": "run-1",
	"scale": "S", "scan": "/tmp/workspace", "scope": "worker", "search": "query", "server": "http://127.0.0.1:7878", "since": "2026-12-14T00:00:00Z", "source": "HEAD", "state": "open", "status": "dead", "submitter": "bob", "task": sampleTask,
	"timeout": "5", "ttl": "60s", "type": "feature", "until": "2026-12-15T00:00:00Z", "watch": sampleTask,
}

func sampleValue(path, flag string) (string, bool) {
	if path == "decision record" && flag == "kind" || path == "residual triage" && flag == "kind" {
		return "leader", true
	}
	if path == "hook test" && flag == "type" {
		return "task.moved", true
	}
	if (path == "event list" || path == "event tail") && flag == "type" {
		return "task.moved", true
	}
	if path == "event tail" && flag == "cursor" {
		return "ep-1:1", true
	}
	if path == "hook test" && flag == "state" {
		return "review", true
	}
	if path == "server export" && flag == "state" {
		return "done", true
	}
	if (path == "review skip" || path == "review open" || path == "resume") && flag == "base" {
		return strings.Repeat("a", 40), true
	}
	if path == "service run" && flag == "log" {
		return sampleAbsPath("/tmp/worker.log"), true
	}
	if path == "service run" && flag == "client-home" {
		return sampleAbsPath("/tmp/client"), true
	}
	if path == "service run" && flag == "login" {
		return "worker", true
	}
	if path == "service msix-supervise" && flag == "role" {
		return "worker", true
	}
	if path == "service msix-supervise" && flag == "seq" {
		return "1", true
	}
	value, ok := sampleValues[flag]
	return value, ok
}

func sampleAbsPath(posix string) string {
	if runtime.GOOS == "windows" {
		return `C:` + strings.ReplaceAll(posix, "/", `\`)
	}
	return posix
}

func valueFlags(c *cobra.Command) []*pflag.Flag {
	var flags []*pflag.Flag
	c.NonInheritedFlags().VisitAll(func(f *pflag.Flag) {
		if f.Name != "help" && f.NoOptDefVal == "" {
			flags = append(flags, f)
		}
	})
	return flags
}

func requiredArguments(leaf leafCommand, skip string) []string {
	if context, ok := flagContexts[leaf.path+"/"+skip]; ok {
		return slices.Clone(context)
	}
	var out []string
	flags := requiredFlags[leaf.path]
	for i := 0; i+1 < len(flags); i += 2 {
		if flags[i] != "--"+skip && flags[i] != "--"+replacedBy[skip] {
			out = append(out, flags[i], flags[i+1])
		}
	}
	if companion := companionFlags[skip]; len(companion) > 0 && leaf.Flags().Lookup(strings.TrimPrefix(companion[0], "--")) != nil {
		out = append(out, companion...)
	}
	return out
}

var replacedBy = map[string]string{"message-file": "message"}

var flagContexts = map[string][]string{
	"resume/base":                      {"--message", "takeover", "--decision", "reference"},
	"start recover/candidate":          {"--verification", "verified"},
	"start recover/verification":       {"--candidate", strings.Repeat("a", 40)},
	"review dispose/file":              {},
	"review open/role":                 {"--role", "Security=required"},
	"review open/requirement-decision": {"--role", "PMQA=required", "--role", "Security=required"},
	"event list/after-seq":             {"--order", "asc"},
	"hook replay/event-id":             {"--scope", "worker"},
	"hook replay/server":               {"--scope", "worker", "--since", "2026-12-14T00:00:00Z"},
	"hook replay/until":                {"--since", "2026-12-14T00:00:00Z", "--scope", "worker"},
	"hook test/event-file":             {"--scope", "worker"},
	"residual triage/category":         {"--accept-proposed", "--kind", "human"},
	"residual triage/task":             {"--accept-proposed", "--kind", "human"},
}

var companionFlags = map[string][]string{
	"cursor": {"--limit", "5"},
	"file":   {"--action", "apply"},

	"requirement-decision": {"--requirements-file", "requirements.json"},

	"timeout": {"--host", "build-b"},
}

func sampleArguments(t *testing.T, leaf leafCommand) []string {
	t.Helper()
	positionals, ok := samplePositionals[leaf.path]
	if !ok {
		t.Fatalf("no sample arguments for %q", leaf.path)
	}
	return slices.Clone(positionals)
}

func platformAbs(t *testing.T, word string) string {
	t.Helper()
	if !strings.HasPrefix(word, "/") {
		return word
	}
	abs, err := filepath.Abs(filepath.FromSlash(word))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

type invocation struct {
	path  string
	args  []string
	flags map[string]string
}

func runStubbed(t *testing.T, args ...string) (code int, got *invocation, stderr string) {
	t.Helper()
	root := cli.NewRoot()
	commandtest.Stub(root, func(c *cobra.Command, args []string) {
		got = &invocation{path: c.CommandPath(), args: slices.Clone(args), flags: map[string]string{}}
		c.Flags().Visit(func(f *pflag.Flag) { got.flags[f.Name] = f.Value.String() })
	})
	code, _, stderr = commandtest.Capture(func() int { return command.Execute(root, args) })
	return code, got, stderr
}

func TestCommandTreeHasEveryCommandPath(t *testing.T) {
	want := slices.Sorted(maps.Keys(samplePositionals))
	var got []string
	for _, leaf := range commandLeaves(cli.NewRoot()) {
		got = append(got, leaf.path)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("command paths differ\n got: %q\nwant: %q", got, want)
	}
	root := cli.NewRoot()
	if cmd, _, err := root.Find([]string{"ls"}); err != nil || cmd.Name() != "list" {
		t.Fatalf("alias ls: %v %v", cmd, err)
	}
	if cmd, _, err := root.Find([]string{"worker"}); err != nil || !cmd.Hidden {
		t.Fatalf("worker must be a hidden command: %v %v", cmd, err)
	}
	if cmd, _, err := root.Find([]string{"service", "run"}); err != nil || !cmd.Hidden {
		t.Fatalf("service run must be a hidden command: %v %v", cmd, err)
	}
	if cmd, _, err := root.Find([]string{"service", "msix-startup"}); err != nil || !cmd.Hidden {
		t.Fatalf("service msix-startup must be a hidden command: %v %v", cmd, err)
	}
	if cmd, _, err := root.Find([]string{"service", "msix-supervise"}); err != nil || !cmd.Hidden {
		t.Fatalf("service msix-supervise must be a hidden command: %v %v", cmd, err)
	}
}

func TestValueFlagsAcceptSpaceAndEqualsForms(t *testing.T) {
	for _, leaf := range commandLeaves(cli.NewRoot()) {
		for _, f := range valueFlags(leaf.Command) {
			value, ok := sampleValue(leaf.path, f.Name)
			if !ok {
				t.Fatalf("%s: no sample value for --%s", leaf.path, f.Name)
			}
			t.Run(leaf.path+"/"+f.Name, func(t *testing.T) {
				base := append(append(strings.Fields(leaf.path), sampleArguments(t, leaf)...), requiredArguments(leaf, f.Name)...)
				if leaf.path == "service run" && f.Name == "login" {
					base = strings.Fields(leaf.path)
				}
				spaced, spacedGot, spacedErr := runStubbed(t, append(slices.Clone(base), "--"+f.Name, value)...)
				joined, joinedGot, joinedErr := runStubbed(t, append(slices.Clone(base), "--"+f.Name+"="+value)...)
				if spaced != 0 || joined != 0 {
					t.Fatalf("exit %d / %d\n%s\n%s", spaced, joined, spacedErr, joinedErr)
				}
				if !maps.Equal(spacedGot.flags, joinedGot.flags) || !slices.Equal(spacedGot.args, joinedGot.args) || spacedGot.flags[f.Name] == "" {
					t.Fatalf("spaced %+v differs from joined %+v", spacedGot, joinedGot)
				}
			})
		}
	}
}

func TestFlagsMayFollowPositionalArguments(t *testing.T) {
	for _, leaf := range commandLeaves(cli.NewRoot()) {
		positionals := sampleArguments(t, leaf)
		flags := valueFlags(leaf.Command)
		if len(positionals) == 0 || len(flags) == 0 {
			continue
		}
		t.Run(leaf.path, func(t *testing.T) {
			f := flags[0]
			path := strings.Fields(leaf.path)
			required := requiredArguments(leaf, f.Name)
			value, _ := sampleValue(leaf.path, f.Name)
			before := append(append(append(slices.Clone(path), required...), "--"+f.Name, value), positionals...)
			after := append(append(append(slices.Clone(path), positionals...), required...), "--"+f.Name, value)
			a, aGot, aErr := runStubbed(t, before...)
			b, bGot, bErr := runStubbed(t, after...)
			if a != 0 || b != 0 {
				t.Fatalf("exit %d / %d\n%s\n%s", a, b, aErr, bErr)
			}
			if !maps.Equal(aGot.flags, bGot.flags) || !slices.Equal(aGot.args, bGot.args) {
				t.Fatalf("flag before %+v differs from flag after %+v", aGot, bGot)
			}
		})
	}
}

func TestWordsAfterDoubleDashArePositional(t *testing.T) {
	for _, leaf := range commandLeaves(cli.NewRoot()) {
		positionals := sampleArguments(t, leaf)
		if len(positionals) == 0 {
			continue
		}
		t.Run(leaf.path, func(t *testing.T) {
			dashed := slices.Clone(positionals)
			dashed[len(dashed)-1] = "-dash-word"
			code, got, stderr := runStubbed(t, append(append(append(strings.Fields(leaf.path), requiredArguments(leaf, "")...), "--"), dashed...)...)
			if code == 0 {
				if got == nil || !slices.Equal(got.args, dashed) {
					t.Fatalf("arguments=%+v", got)
				}
				return
			}

			if strings.Contains(stderr, "unknown option") || code != 2 {
				t.Fatalf("exit=%d stderr=%s", code, stderr)
			}
		})
	}
}

func TestUnknownFlagIsAnArgumentError(t *testing.T) {
	for _, leaf := range commandLeaves(cli.NewRoot()) {
		t.Run(leaf.path, func(t *testing.T) {
			args := append(append(append(strings.Fields(leaf.path), sampleArguments(t, leaf)...), requiredArguments(leaf, "")...), "--no-such-flag")
			code, _, stderr := runStubbed(t, args...)
			if code != 2 || !strings.Contains(stderr, "--no-such-flag") {
				t.Fatalf("exit=%d stderr=%s", code, stderr)
			}
		})
	}
}

func TestArgumentErrorsAreLocalizedAndShowTheSyntax(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		cn   string
		en   string
	}{
		{"unknown flag", []string{"show", "--no-such-flag"}, "未知选项 --no-such-flag", "unknown option --no-such-flag"},
		{"missing value", []string{"show", sampleTask, "--document"}, "选项 --document 需要一个值", "option --document requires a value"},
		{"argument count", []string{"show"}, "需要 1 个参数，实际给出 0 个", "expected 1 argument(s), got 0"},
	} {
		for language, want := range map[string]string{"cn": test.cn, "en": test.en} {
			t.Run(test.name+"/"+language, func(t *testing.T) {
				result := runCLI(t, append([]string{"--lang", language}, test.args...)...)
				code, stderr := result.code, result.stderr
				if code != 2 || !strings.Contains(stderr, want) || !strings.Contains(stderr, "kander show [--brief | --section <NAME>... | --document <relative-path>] <task-id>") {
					t.Fatalf("exit=%d stderr=%s", code, stderr)
				}
			})
		}
	}
}

func TestContractUsageErrorsExitTwo(t *testing.T) {
	for _, args := range [][]string{
		{"show", sampleTask, "--document", "a.md", "--document", "b.md"},
		{"list", "--agent-status"},
		{"move", sampleTask, "done", "--dispatch-id", "d1"},
		{"update", sampleTask, "--document", "spec.md"},
		{"resume", "--adopt", sampleTask},
		{"resume", "--base", strings.Repeat("a", 40), "--message", "text", sampleTask},
		{"resume", "--adopt", "--decision", "x", "--base", strings.Repeat("a", 40), sampleTask},
		{"resume", "--decision", "x", "--base", "short", "--message", "text", sampleTask},
		{"resume", "--release", "--decision", "x", "--message", "m", sampleTask},
		{"coordinator", "recover", "relative.json"},
		{"subscribe", "20261118-sample-group", sampleTask},
		{"list", "--group", "20261118-sample-group"},
		{"events", "list", "--group", "20261118-sample-group"},
		{"events", "tail", "--group", "20261118-sample-group"},
		{"residual", "list", "--group", "20261118-sample-group"},
		{"notify", "--message", "text", "--kind", "fix", sampleTask},
		{"resume", "--message", "text", "--dispatch-id", "dispatch-1", sampleTask},
		{"request", sampleTask, "fix", "text"},
		{"request", sampleTask, "sync", "text"},
		{"request", sampleTask, "wrap-up", "text"},
	} {
		if result := runKander(t, args...); result.code != 2 {
			t.Errorf("%v: exit=%d stderr=%s", args, result.code, result.stderr)
		}
	}
}

func TestRemovedAndRetiredForms(t *testing.T) {
	for _, test := range []struct {
		args []string
		code int
	}{
		{[]string{"init", "--maintenance"}, 2},
		{[]string{"list", "--mobile"}, 2},
		{[]string{"server", "start", "-data", "x"}, 2},
		{[]string{"completion"}, 2},
		{[]string{"completion", "bash"}, 2},
		{[]string{"worker", "extra"}, 2},
		{[]string{"worker", "--bogus"}, 2},
		{[]string{"--lang", "fr", "version"}, 2},
		{[]string{"nosuchcommand"}, 2},
		{[]string{"dispatch"}, 2},
		{[]string{"dispatch", "nosuch"}, 2},
		{[]string{"server", "import", "--project", "demo", "--remote", "https://example.com/r.git"}, 2},
	} {
		if result := runKander(t, test.args...); result.code != test.code {
			t.Errorf("%v: exit=%d stderr=%s", test.args, result.code, result.stderr)
		}
	}
	help := runCLI(t, "worker", "--help")
	if help.code != 0 || strings.Count(strings.TrimSpace(help.stdout), "\n") != 0 || !strings.Contains(help.stdout, "internally") {
		t.Fatalf("worker --help: exit=%d stdout=%q", help.code, help.stdout)
	}
	runHelp := runCLI(t, "service", "run", "--help")
	if runHelp.code != 0 || strings.Count(strings.TrimSpace(runHelp.stdout), "\n") != 0 || !strings.Contains(runHelp.stdout, "internally") {
		t.Fatalf("service run --help: exit=%d stdout=%q", runHelp.code, runHelp.stdout)
	}
	msixStartupHelp := runCLI(t, "service", "msix-startup", "--help")
	if msixStartupHelp.code != 0 || strings.Count(strings.TrimSpace(msixStartupHelp.stdout), "\n") != 0 || !strings.Contains(msixStartupHelp.stdout, "internally") {
		t.Fatalf("service msix-startup --help: exit=%d stdout=%q", msixStartupHelp.code, msixStartupHelp.stdout)
	}
	msixSuperviseHelp := runCLI(t, "service", "msix-supervise", "--help")
	if msixSuperviseHelp.code != 0 || strings.Count(strings.TrimSpace(msixSuperviseHelp.stdout), "\n") != 0 || !strings.Contains(msixSuperviseHelp.stdout, "internally") {
		t.Fatalf("service msix-supervise --help: exit=%d stdout=%q", msixSuperviseHelp.code, msixSuperviseHelp.stdout)
	}
}

var syntaxFlag = regexp.MustCompile(`--[a-z][a-z-]*`)

func contractPaths(t *testing.T) map[string]map[string]bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "rules", "snippets", "commands", "*.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("contracts: %v %v", files, err)
	}
	paths := map[string]map[string]bool{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(file) == "README.md" || filepath.Base(file) == "INDEX.md" {
			continue
		}
		for _, line := range rules.CommandSyntaxLines(string(data)) {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "kander ") {
				continue
			}
			for _, path := range rules.SyntaxPaths(line) {
				if paths[path] == nil {
					paths[path] = map[string]bool{}
				}
				for _, flag := range syntaxFlag.FindAllString(line, -1) {
					paths[path][flag] = true
				}
			}
		}
	}
	return paths
}

func TestRegisteredFlagsMatchContractSyntax(t *testing.T) {
	contract := contractPaths(t)
	leaves := map[string]leafCommand{}
	for _, leaf := range commandLeaves(cli.NewRoot()) {
		leaves[leaf.path] = leaf
	}
	for path, flags := range contract {

		if flags["--json"] || flags["--lang"] {
			t.Errorf("the contract Syntax of `kander %s` names a global flag", path)
		}
		leaf, ok := leaves[path]
		if !ok {
			t.Errorf("the contract names `kander %s`, which the command tree does not have", path)
			continue
		}
		registered := map[string]bool{}
		leaf.NonInheritedFlags().VisitAll(func(f *pflag.Flag) {
			if f.Name != "help" {
				registered["--"+f.Name] = true
			}
		})
		if global := leaf.InheritedFlags().Lookup("json"); global == nil {
			t.Errorf("kander %s does not inherit the global --json", path)
		}
		if !maps.Equal(registered, flags) {
			t.Errorf("kander %s: registered %v, contract %v", path, slices.Sorted(maps.Keys(registered)), slices.Sorted(maps.Keys(flags)))
		}
	}
	for path, leaf := range leaves {
		if _, ok := contract[path]; !ok && !leaf.Hidden {
			t.Errorf("no contract Syntax line names `kander %s`", path)
		}
	}
}

func TestGeneratedCommandLinesParse(t *testing.T) {
	dir := t.TempDir()
	for name, args := range map[string][]string{
		"server start":  servicectl.ServerStartArguments(dir, servicectl.StartOptions{Listen: "127.0.0.1:7878", TTL: 90e9, Renew: 30e9}),
		"worker":        remote.WorkerArguments(),
		"version probe": command.VersionArguments(),
	} {
		t.Run(name, func(t *testing.T) { assertParses(t, args) })
	}
}

func TestFreeTextThatStartsWithADashParses(t *testing.T) {
	for _, line := range []string{
		"notify --message -leading " + sampleTask,
		"resume --agent claude --timeout 61 --message -leading --decision -x " + sampleTask,
		"new chore slug -- -leading title",
		"request " + sampleTask + " note -- -leading message",
		"request answer " + sampleTask + " request-1 done -- -leading note",
	} {
		assertParses(t, strings.Fields(line))
	}
}

func TestStdinDashParsesThroughPflag(t *testing.T) {
	for _, line := range []string{
		"new --description-file - chore slug A title",
		"update " + sampleTask + " --document spec.md --file - --expect-revision 1",
		"update " + sampleTask + " --document spec.md --file /abs/spec.md --contract-decision-file - --expect-revision 1",
		"decision record " + sampleTask + " --kind human --file -",
		"residual record " + sampleTask + " --file -",
		"residual triage --file - --proposal",
		"notify --message-file - " + sampleTask,
		"resume --message-file - " + sampleTask,
		"review --task " + sampleTask + " --batch-id b1 --requirements-file - /abs/repo base head PMQA goal",
		"review --task " + sampleTask + " --batch-id b1 --advance-file - /abs/repo base head PMQA goal",
		"review plan /abs/repo -",
		"review extend-plan /abs/repo -",
		"review assign /abs/repo -",
		"review disposition /abs/repo - 3",
		"review interpret /abs/repo -",
		"review map-legacy /abs/repo -",
		"review abandon /abs/repo -",
		"review advance /abs/repo -",
		"review close /abs/repo -",
		"issue result 42 --card " + sampleTask + " --action apply --file -",
		"hook test myhook --event-file -",
	} {
		assertParses(t, strings.Fields(line))
	}
}

func assertParses(t *testing.T, args []string) {
	t.Helper()
	if code, _, stderr := runStubbed(t, args...); code != 0 {
		t.Errorf("kander %s: exit=%d %s", strings.Join(args, " "), code, stderr)
	}
}

func TestEveryCommandHasAContractAndTheOtherWayAround(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "rules", "snippets", "commands", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	contracts := map[string]bool{}
	for _, file := range files {
		if name := strings.TrimSuffix(filepath.Base(file), ".md"); name != "README" && name != "INDEX" {
			contracts[name] = true
		}
	}
	commands := map[string]bool{}
	for _, c := range cli.NewRoot().Commands() {

		if c.Hidden || c.Name() == "help" || c.Name() == "request" {
			continue
		}
		commands[c.Name()] = true
	}
	if !maps.Equal(commands, contracts) {
		t.Fatalf("commands %v\ncontracts %v", slices.Sorted(maps.Keys(commands)), slices.Sorted(maps.Keys(contracts)))
	}
}

func TestJobBootstrapTakesItsCommandLineVerbatim(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the bootstrap runs a real job object on Windows")
	}

	if result := runKander(t, "review", "job-bootstrap", "event", "codex", "--model", "x", "--unknown", "--", "-y"); result.code != 125 {
		t.Fatalf("exit=%d stderr=%s", result.code, result.stderr)
	}
}
