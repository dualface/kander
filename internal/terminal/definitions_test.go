package terminal

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

// isolateDefinitions points the user directories at temporary share
// directories and starts from the given embedded definitions.
func isolateDefinitions(t *testing.T, embedded ...*loadedDefinition) (global string) {
	t.Helper()
	root := t.TempDir()
	global = filepath.Join(root, "global")
	definitionRegistry.Lock()
	saved := definitionRegistry.embedded
	definitionRegistry.embedded = embedded
	definitionRegistry.userLoaded = false
	definitionRegistry.Unlock()
	savedDirs := DefinitionDirs
	DefinitionDirs = func() []DefinitionDir {
		return []DefinitionDir{
			{Source: SourceGlobal, Root: global, Path: filepath.Join(global, DefinitionsDirName)},
		}
	}
	t.Cleanup(func() {
		DefinitionDirs = savedDirs
		definitionRegistry.Lock()
		definitionRegistry.embedded = saved
		definitionRegistry.Unlock()
		ReloadDefinitions()
	})
	return global
}

func writeDefinition(t *testing.T, share, name string, data []byte) string {
	t.Helper()
	dir := filepath.Join(share, DefinitionsDirName)
	testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	path := filepath.Join(dir, name+".json")
	testassert.NoErr(t, os.WriteFile(path, data, 0o644))
	return path
}

func fixtureWith(t *testing.T, name, launcher, binary string) []byte {
	t.Helper()
	return mutateFixture(t, func(root map[string]any) {
		root["name"], root["binary"] = name, binary
		launchers := object(root, "launchers")
		spec := launchers["faketerm"]
		delete(launchers, "faketerm")
		launchers[launcher] = spec
	})
}

func embeddedFixture(t *testing.T, binary string) *loadedDefinition {
	t.Helper()
	def, err := DecodeDefinition("definitions/faketerm.json", fixtureWith(t, "faketerm", "faketerm", binary))
	testassert.NoErr(t, err)
	loaded, err := newLoadedDefinition(SourceEmbedded, "definitions/faketerm.json", def)
	testassert.NoErr(t, err)
	return loaded
}

func executableOf(t *testing.T, launcher string) string {
	t.Helper()
	backend, ok := Lookup(launcher)
	testassert.True(t, ok, "launcher %s not loaded", launcher)
	return backend.Executable()
}

func TestDefinitionSearchPathPrecedence(t *testing.T) {
	resetLanguage(t)
	global := isolateDefinitions(t, embeddedFixture(t, "embedded-term"))
	testassert.Eq(t, executableOf(t, "faketerm"), "embedded-term", "embedded binary")

	globalPath := writeDefinition(t, global, "faketerm", fixtureWith(t, "faketerm", "faketerm", "global-term"))
	ReloadDefinitions()
	testassert.Eq(t, executableOf(t, "faketerm"), "global-term", "global must replace embedded, binary")
	reports := DefinitionReports()
	testassert.False(t, len(reports) != 1 || reports[0].Path != globalPath || !reports[0].Active, "reports=%+v", reports)
	testassert.NoErr(t, // A corrupt global file is reported and the embedded definition stays.
		os.WriteFile(globalPath, []byte(`{"schema_version": 1,`), 0o644))
	ReloadDefinitions()
	testassert.Eq(t, executableOf(t, "faketerm"), "embedded-term", "corrupt global file must fall back, binary")
	reports = DefinitionReports()
	testassert.False(t, len(reports) != 1 || reports[0].Err == nil || !strings.Contains(reports[0].Err.Error(), globalPath), "reports=%+v", reports)
	testassert.NoErr(t, // Removing the file restores the embedded definition.
		os.Remove(globalPath))
	ReloadDefinitions()
	if got := executableOf(t, "faketerm"); got != "embedded-term" || len(DefinitionReports()) != 0 {
		t.Fatalf("binary=%s reports=%+v", got, DefinitionReports())
	}
}

func TestDefaultDefinitionDirsAreTheGlobalShareOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dirs := defaultDefinitionDirs()
	want := filepath.Join(home, ".local", "share", "kander", DefinitionsDirName)
	testassert.False(t, len(dirs) != 1 || dirs[0].Source != SourceGlobal || dirs[0].Path != want, "dirs=%+v want %s", dirs, want)
}

func TestUserDefinitionLaunchersReachConfigValidation(t *testing.T) {
	resetLanguage(t)
	global := isolateDefinitions(t)
	testassert.False(t, config.ValidLauncherName("zellij"), "launcher valid before its definition exists")
	path := writeDefinition(t, global, "zellij", fixtureWith(t, "zellij", "zellij", "zellij"))
	ReloadDefinitions()
	if !config.ValidLauncherName("zellij") {
		t.Fatalf("launcher names=%q", config.LauncherNames())
	}
	if backend, _, ok := ParseWindow("zellij:w1:p1"); !ok || backend.Name() != "zellij" {
		t.Fatal("WINDOW of a definition launcher is not parsed")
	}
	testassert.NoErr(t, os.WriteFile(path, []byte("not json"), 0o644))
	ReloadDefinitions()
	testassert.False(t, config.ValidLauncherName("zellij") || !config.ValidLauncherName("tmux"), "a damaged definition must drop only its own launcher")
}

func TestDefinitionLauncherConflicts(t *testing.T) {
	resetLanguage(t)
	global := isolateDefinitions(t, embeddedFixture(t, "embedded-term"))
	writeDefinition(t, global, "other", fixtureWith(t, "other", "faketerm", "other-term"))
	writeDefinition(t, global, "reserved", fixtureWith(t, "reserved", "auto", "reserved-term"))
	ReloadDefinitions()
	reports := DefinitionReports()
	testassert.Eq(t, len(reports), 2, "reports=%+v", reports)
	for _, report := range reports {
		testassert.False(t, report.Err == nil || report.Active, "conflicting definition accepted: %+v", report)
	}
	testassert.False(t, !strings.Contains(reports[0].Err.Error(), "already provided by definition faketerm") || !strings.Contains(reports[1].Err.Error(), "reserved"), "reports=%+v", reports)
	testassert.Eq(t, executableOf(t, "faketerm"), "embedded-term", "binary")
}

func TestDefinitionFilesAreReadWithoutFollowingLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	resetLanguage(t)
	global := isolateDefinitions(t)
	target := filepath.Join(t.TempDir(), "zellij.json")
	testassert.NoErr(t, os.WriteFile(target, fixtureWith(t, "zellij", "zellij", "zellij"), 0o644))
	dir := filepath.Join(global, DefinitionsDirName)
	testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	testassert.NoErr(t, os.Symlink(target, filepath.Join(dir, "zellij.json")))
	ReloadDefinitions()
	reports := DefinitionReports()
	testassert.False(t, len(reports) != 1 || reports[0].Err == nil, "symlinked definition accepted: %+v", reports)
	testassert.False(t, testassert.OkOf(Lookup("zellij")), "symlinked definition registered")
}

func TestAutoResolutionOrdersDefinitionsByPriority(t *testing.T) {
	resetLanguage(t)
	global := isolateDefinitions(t)
	low := mutateFixture(t, func(root map[string]any) {
		root["name"] = "low"
		launchers := object(root, "launchers")
		launchers["low"] = launchers["faketerm"]
		delete(launchers, "faketerm")
		object(root, "launchers", "low")["auto_priority"] = 5
	})
	writeDefinition(t, global, "low", low)
	writeDefinition(t, global, "zhigh", fixtureWith(t, "zhigh", "zhigh", "zhigh"))
	ReloadDefinitions()
	env := func(name string) string {
		if name == "FAKETERM" {
			return "1"
		}
		return ""
	}
	backend, ok := ResolveAuto(false, env)
	testassert.False(t, !ok || backend.Name() != "zhigh", "auto=%v ok=%v", backend, ok)
	testassert.False(t, testassert.OkOf(ResolveAuto(false, func(string) string { return "" })), "auto resolved without the required environment")
}

func TestFixtureDefinitionIsValid(t *testing.T) {
	resetLanguage(t)
	testassert.NoErr(t, testassert.ErrOf(DecodeDefinition("/share/terminals/faketerm.json", []byte(fixtureDefinition))))
}

// Each case changes one thing of the valid fixture; the error must name the
// file and locate the problem by operation, step and field.
func TestDefinitionValidationRejects(t *testing.T) {
	resetLanguage(t)
	RegisterHook("validate-test-hook", func(context.Context, HookCall) HookResult { return HookResult{Status: HookOK} })
	cases := []struct {
		name   string
		change func(root map[string]any)
		want   []string
	}{
		{"unknown schema version", func(r map[string]any) { r["schema_version"] = 2 }, []string{"field schema_version", "unknown schema version 2"}},
		{"unknown top-level field", func(r map[string]any) { r["scripts"] = []any{} }, []string{`unknown field "scripts"`}},
		{"name differs from file", func(r map[string]any) { r["name"] = "other" }, []string{"field name", "does not match the file name"}},
		{"required operation missing", func(r map[string]any) { delete(object(r, "ops"), "reverse_lookup") }, []string{"required operation reverse_lookup is missing"}},
		{"capability operation missing", func(r map[string]any) { delete(object(r, "ops"), "focus") }, []string{"required operation focus is missing"}},
		{"operation without capability", func(r map[string]any) { object(r, "capabilities")["wait_output"] = false }, []string{"operation wait_output is declared but its capability is false"}},
		{"unknown operation", func(r map[string]any) { object(r, "ops")["attach"] = map[string]any{} }, []string{"field ops.attach", "unknown operation"}},
		{"empty steps", func(r map[string]any) { object(r, "ops", "run_command")["steps"] = []any{} }, []string{"op run_command", "field steps", "must not be empty"}},
		{"output source file", func(r map[string]any) {
			firstStep(r, "read_output")["output"] = map[string]any{"source": "file", "parse": "raw"}
		}, []string{"op read_output", "step steps[0]", "field output", "not allowed for terminal"}},
		{"output ndjson", func(r map[string]any) {
			firstStep(r, "read_output")["output"] = map[string]any{"source": "stdout", "format": "ndjson", "parse": "json_field:text"}
		}, []string{"field output.format", "whole-document form only"}},
		{"field primitive", func(r map[string]any) { firstStep(r, "topology")["fields"] = map[string]any{"count": "xpath:/a"} }, []string{"field fields.count", "must be raw"}},
		{"field regex groups", func(r map[string]any) { firstStep(r, "topology")["fields"] = map[string]any{"count": "regex:(a)(b)"} }, []string{"exactly one capturing group"}},
		{"reserved field name", func(r map[string]any) { firstStep(r, "topology")["fields"] = map[string]any{"ok": "raw"} }, []string{"field fields.ok", "reserved"}},
		{"fields without store", func(r map[string]any) { delete(firstStep(r, "topology"), "store") }, []string{"field store", "need a store name"}},
		{"bad poll until", func(r map[string]any) { object(firstStep(r, "wait_ready"), "poll")["until"] = "forever" }, []string{"op wait_ready", "field poll.until"}},
		{"matched outside wait_output", func(r map[string]any) { object(firstStep(r, "wait_ready"), "poll")["until"] = "matched" }, []string{"field poll.until", "only valid there"}},
		{"bad poll interval", func(r map[string]any) { object(firstStep(r, "wait_ready"), "poll")["interval"] = "soon" }, []string{"field poll.interval", "invalid duration"}},
		{"timeout_ms outside wait ops", func(r map[string]any) {
			firstStep(r, "run_command")["poll"] = map[string]any{"interval": "5ms", "timeout": "{timeout_ms}", "until": "nonempty"}
		}, []string{"op run_command", "field poll.timeout", "wait_ready and wait_output"}},
		{"bad on_error", func(r map[string]any) { firstStep(r, "run_command")["on_error"] = "ignore" }, []string{"field on_error", "must be fail, continue or meta_missing"}},
		{"bad step timeout", func(r map[string]any) { firstStep(r, "run_command")["timeout"] = "-1s" }, []string{"field timeout", "must be positive"}},
		{"bad step delay", func(r map[string]any) { firstStep(r, "run_command")["delay"] = "soon" }, []string{"field delay", "invalid duration"}},
		{"negative step delay", func(r map[string]any) { firstStep(r, "run_command")["delay"] = "-1s" }, []string{"field delay", "must be positive"}},
		{"placeholder step delay", func(r map[string]any) { firstStep(r, "run_command")["delay"] = "{timeout_ms}" }, []string{"field delay", "invalid duration"}},
		{"step delay over limit", func(r map[string]any) { firstStep(r, "run_command")["delay"] = "6s" }, []string{"field delay", "exceeds 5s"}},
		{"fail step with delay", func(r map[string]any) {
			object(r, "ops", "run_command")["steps"] = []any{map[string]any{"fail": "nope", "delay": "1s"}}
		}, []string{"field fail", "only when and fail"}},
		{"stop_on_success type", func(r map[string]any) { firstStep(r, "run_command")["stop_on_success"] = "yes" }, []string{"stop_on_success"}},
		{"when references later store", func(r map[string]any) {
			step := firstStep(r, "pane_facts")
			step["when"] = "field:step.marker.text=x"
		}, []string{"op pane_facts", "step steps[0]", "field when", `unknown name "step.marker.text"`}},
		{"when unknown form", func(r map[string]any) { firstStep(r, "run_command")["when"] = "always" }, []string{"field when", "unknown condition"}},
		{"store name", func(r map[string]any) { firstStep(r, "read_output")["store"] = "Out" }, []string{"field store", "must match"}},
		{"argv and fail", func(r map[string]any) { firstStep(r, "run_command")["fail"] = "nope" }, []string{"exactly one of argv and fail"}},
		{"unknown placeholder", func(r map[string]any) { firstStep(r, "run_command")["argv"] = []any{"run", "{window}"} }, []string{"field argv[1]", "unknown placeholder {window}"}},
		{"unescaped brace", func(r map[string]any) { firstStep(r, "run_command")["argv"] = []any{"run", "#{session_id}"} }, []string{"field argv[1]", "unknown placeholder {session_id}"}},
		{"newline in template", func(r map[string]any) { firstStep(r, "run_command")["argv"] = []any{"run", "a\nb"} }, []string{"field argv[1]", "control character U+000A"}},
		{"empty argv element", func(r map[string]any) { firstStep(r, "run_command")["argv"] = []any{"run", ""} }, []string{"field argv[1]", "empty argv element"}},
		{"unknown message id", func(r map[string]any) {
			firstStep(r, "run_command")["messages"] = map[string]any{"exit": map[string]any{"id": "launch.no_such_message"}}
		}, []string{"field messages.exit", "unknown message id"}},
		{"candidates without values", func(r map[string]any) {
			object(r, "ops")["prepare"] = map[string]any{"candidates": map[string]any{"values": []any{}, "steps": []any{}, "select": []any{}}}
		}, []string{"op prepare", "field candidates.values"}},
		{"candidate select result field", func(r map[string]any) {
			object(r, "ops")["prepare"] = map[string]any{"candidates": map[string]any{
				"values": []any{"a"}, "steps": []any{map[string]any{"argv": []any{"probe", "{candidate}"}}},
				"select": []any{map[string]any{"when": "prev_ok", "result": map[string]any{"window": "{candidate}"}}},
			}}
		}, []string{"field candidates.select[0].result.window", "is not a result field"}},
		{"fallback sees candidate stores", func(r map[string]any) {
			object(r, "ops")["prepare"] = map[string]any{"candidates": map[string]any{
				"values": []any{"a"}, "steps": []any{map[string]any{"store": "probe", "argv": []any{"probe", "{candidate}"}}},
				"select":   []any{map[string]any{"when": "prev_ok", "result": map[string]any{"session": "{candidate}"}}},
				"fallback": []any{map[string]any{"fail": "{step.probe.detail}"}},
			}}
		}, []string{"step candidates.fallback[0]", "unknown placeholder {step.probe.detail}"}},
		{"requires platform", func(r map[string]any) { object(r, "launchers", "faketerm", "requires")["platform"] = "linux" }, []string{"field launchers.faketerm.requires.platform"}},
		{"requires env name", func(r map[string]any) {
			object(r, "launchers", "faketerm", "requires")["env"] = []any{map[string]any{"name": "BAD-NAME"}}
		}, []string{"field launchers.faketerm.requires.env[0].name"}},
		{"auto outside a session", func(r map[string]any) { object(r, "launchers", "faketerm", "requires")["inside_session"] = false }, []string{"field launchers.faketerm.auto_priority"}},
		{"launcher name", func(r map[string]any) {
			launchers := object(r, "launchers")
			launchers["Fake:Term"] = launchers["faketerm"]
			delete(launchers, "faketerm")
		}, []string{"field launchers.Fake:Term", "launcher name must match"}},
		{"unregistered hook", func(r map[string]any) { r["hooks"] = map[string]any{"focus_pane": "no-such-hook"} }, []string{"field hooks.focus_pane", `hook "no-such-hook" is not registered`}},
		{"title joined with other text", func(r map[string]any) {
			firstStep(r, "create_container")["argv"] = []any{"new", "--title={title}"}
		}, []string{"field argv[1]", "{title} must be the whole template"}},
		{"title inside a shell template", func(r map[string]any) {
			firstStep(r, "create_container")["argv"] = []any{"sh", "-c", "tab {title} && {cwd}"}
		}, []string{"field argv[2]", "{title} must be the whole template"}},
		{"unknown hook point", func(r map[string]any) { r["hooks"] = map[string]any{"attach": "validate-test-hook"} }, []string{"field hooks.attach", "unknown mount point"}},
		{"focus operation is not a mount point", func(r map[string]any) { r["hooks"] = map[string]any{"focus": "validate-test-hook"} }, []string{"field hooks.focus", "unknown mount point (report_session, focus_pane, place_container)"}},
		{"rows split", func(r map[string]any) { object(r, "ops", "reverse_lookup", "rows")["split"] = "json" }, []string{"field rows.split", "json_array:<dotted.path>"}},
		{"topology row result field", func(r map[string]any) {
			object(r, "ops", "topology")["rows"] = map[string]any{"from": "topo", "fields": map[string]any{"pane": "raw"}, "match": "prev_ok", "result": map[string]any{"session": "{row.pane}", "pane": "{row.pane}"}}
		}, []string{"op topology", "field rows.result.session", "is not a row result field of topology"}},
		{"session report without hook", func(r map[string]any) { object(r, "capabilities")["session_report"] = true }, []string{"field hooks.report_session"}},
		{"error rule kind", func(r map[string]any) { object(r, "errors")["gone"] = []any{"signal:9"} }, []string{"field errors.gone[0]", "unknown kind"}},
		{"error rule regex", func(r map[string]any) { object(r, "errors")["meta_missing"] = []any{"stderr:(unclosed"} }, []string{"field errors.meta_missing[0]", "does not compile"}},
		{"error rule json", func(r map[string]any) { object(r, "errors")["gone"] = []any{"stdout_json:error.code"} }, []string{"field errors.gone[0]"}},
		{"address field name", func(r map[string]any) {
			r["address"] = []any{map[string]any{"name": "tab"}, map[string]any{"name": "pane"}}
		}, []string{"field address[0].name"}},
		{"address without pane", func(r map[string]any) { r["address"] = []any{map[string]any{"name": "container"}} }, []string{"field address", "must include pane"}},
		{"address pattern group", func(r map[string]any) {
			r["address"] = []any{map[string]any{"name": "container", "pattern": "(w\\d+)"}, map[string]any{"name": "pane"}}
		}, []string{"field address[0].pattern", "capturing groups"}},
		{"container capability", func(r map[string]any) { object(r, "capabilities")["container"] = false }, []string{"field capabilities.container"}},
		{"program status without agent identity", func(r map[string]any) { object(r, "capabilities")["program_status"] = true }, []string{"field capabilities.program_status", "requires agent_identity"}},
		{"auto_only with skip_auto", func(r map[string]any) {
			object(r, "launchers", "faketerm", "requires")["env"] = []any{map[string]any{"name": "FAKETERM", "auto_only": true, "skip_auto": true}}
		}, []string{"field launchers.faketerm.requires.env[0].auto_only", "excludes skip_auto"}},
		{"gone_when outside facts", func(r map[string]any) {
			step := firstStep(r, "read_output")
			step["gone_when"] = "field_missing:step.out.text"
		}, []string{"op read_output", "field gone_when", "only pane_facts and container_exists"}},
		{"gone message without gone_when", func(r map[string]any) {
			firstStep(r, "read_output")["messages"] = map[string]any{"gone": "closed"}
		}, []string{"field messages.gone", "only used with gone_when"}},
		{"version args placeholder", func(r map[string]any) { r["version_args"] = []any{"{env.HOME}"} }, []string{"field version_args[0]", "take no placeholders"}},
		{"requires env message", func(r map[string]any) {
			object(r, "launchers", "faketerm", "requires")["env"] = []any{map[string]any{"name": "FAKETERM", "message": "{window}"}}
		}, []string{"field launchers.faketerm.requires.env[0].message", "unknown placeholder {window}"}},
		{"row check without condition", func(r map[string]any) {
			object(r, "ops", "reverse_lookup", "rows")["checks"] = []any{map[string]any{"message": "bad"}}
		}, []string{"field rows.checks[0].when", "must not be empty"}},
		{"binary relative path", func(r map[string]any) { r["binary"] = "bin/faketerm" }, []string{"field binary"}},
		{"rows outside reverse lookup", func(r map[string]any) {
			object(r, "ops", "read_output")["rows"] = object(r, "ops", "reverse_lookup")["rows"]
		}, []string{"op read_output", "field rows"}},
		{"session outside reverse lookup", func(r map[string]any) {
			object(r, "ops", "topology")["rows"] = map[string]any{
				"from": "topo", "fields": map[string]any{"pane": "raw"}, "match": "prev_ok",
				"session": map[string]any{"kind": "pane", "value": "pane"}, "result": map[string]any{"pane": "{row.pane}"}}
		}, []string{"op topology", "field rows.session", "only reverse_lookup"}},
		{"session names unknown fields", func(r map[string]any) {
			object(r, "ops", "reverse_lookup", "rows")["session"] = map[string]any{"kind": "nope", "value": "nada"}
		}, []string{"field rows.session", "must name extracted rows.fields"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeDefinition("/share/terminals/faketerm.json", mutateFixture(t, tc.change))
			testassert.Err(t, err, "definition accepted")
			for _, want := range append([]string{"/share/terminals/faketerm.json"}, tc.want...) {
				testassert.Contains(t, err.Error(), want, "error %q does not contain %q", err, want)
			}
		})
	}
}

func TestDefinitionTemplateRules(t *testing.T) {
	resetLanguage(t)
	accepted := mutateFixture(t, func(r map[string]any) {
		firstStep(r, "read_output")["argv"] = []any{"display", "-F", "#{{session_id}}\t#{{pane_id}}", "{{literal}}", "{pane}"}
	})
	def, err := DecodeDefinition("faketerm.json", accepted)
	testassert.NoErr(t, err, "escaped braces and TAB rejected")
	backend, err := NewDeclarativeBackend(def, "faketerm", func(string) string { return "" })
	testassert.NoErr(t, err)
	var got []string
	conn := recordingConn(&got)
	testassert.NoErr(t, testassert.ErrOf(backend.ReadOutput(context.Background(), conn, "%1 {not a placeholder}")))
	want := []string{"display", "-F", "#{session_id}\t#{pane_id}", "{literal}", "%1 {not a placeholder}"}
	testassert.Eq(t, strings.Join(got, "|"), strings.Join(want, "|"), "argv=%q want %q", got, want)
	for _, value := range []string{"line\nbreak", "carriage\rreturn", "nul\x00byte"} {
		err := backend.DeliverText(context.Background(), conn, "%1", value)
		testassert.False(t, err == nil || err.Error() != "the value of placeholder text contains a line break or NUL", "runtime value %q: err=%v", value, err)
	}
	testassert.NoErr(t, backend.DeliverText(context.Background(), conn, "%1", "tab\tand {braces}"), "runtime TAB or braces rejected")
}
