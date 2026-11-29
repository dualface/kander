package terminal

import (
	"context"
	"os"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
)

func withBaseEnvironment(t *testing.T, extra ...string) {
	t.Helper()
	process.SetBaseEnvironment(append(os.Environ(), extra...))
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
}

// Every runner gives its command the base environment of the worker.
func TestRunnersUseTheBaseEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a POSIX shell")
	}
	withBaseEnvironment(t, "ANDROID_HOME=/x", "KANDER_BASE_DROP=gone")
	script := []string{"-c", `printf '%s|%s' "$ANDROID_HOME" "$KANDER_BASE_DROP"`}
	ctx := context.Background()
	runs := map[string]func() (string, error){
		"ProbeRunner": func() (string, error) { r, err := ProbeRunner(ctx, "/bin/sh", script); return r.Stdout, err },
		"ProbeInputRunner": func() (string, error) {
			r, err := ProbeInputRunner(ctx, "/bin/sh", script, "")
			return r.Stdout, err
		},
		"SpawnRunner":   func() (string, error) { r, err := SpawnRunner(ctx, "/bin/sh", script); return r.Stdout, err },
		"VersionOutput": func() (string, error) { return VersionOutput("/bin/sh", script) },
	}
	for name, run := range runs {
		if out, err := run(); err != nil || out != "/x|gone" {
			t.Errorf("%s: %q, %v", name, out, err)
		}
	}
	r, err := ProbeEnvRunner(ctx, "/bin/sh", script, []string{"KANDER_BASE_DROP"})
	if err != nil || r.Stdout != "/x|" {
		t.Errorf("ProbeEnvRunner: %q, %v", r.Stdout, err)
	}
}

// The {env.NAME} placeholders of a loaded definition read the base environment.
func TestLoadedDefinitionPlaceholdersReadTheBaseEnvironment(t *testing.T) {
	resetLanguage(t)
	backend := declarativeOp(t, OpReadOutput, `{"steps": [{"store": "out", "argv": ["read"]}], "result": {"text": "{step.out.text}"}}`, func(root map[string]any) {
		object(root, "ops", "create_container")["steps"] = []any{map[string]any{
			"store": "new", "argv": []any{"new", "{env.KANDER_BASE_WORKSPACE}"},
			"output": map[string]any{"source": "stdout", "parse": "json_field:result.id"},
			"fields": map[string]any{"container": "regex:^([^/]+)/", "pane": "regex:/(.+)$"},
		}}
	})
	fake := terminaltest.New(t, reply(`{"result":{"id":"w1/p1"}}`, "new"))
	withBaseEnvironment(t, "KANDER_BASE_WORKSPACE=from-base")
	loaded, err := newLoadedDefinition("test", "faketerm.json", backend.def)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loaded.backends[0].CreateContainer(fakeConn(fake), Target{}, "/w", "l"); err != nil {
		t.Fatal(err)
	}
	if calls := fake.Calls(t); len(calls) != 1 || calls[0][1] != "from-base" {
		t.Fatalf("calls %q", calls)
	}
}
