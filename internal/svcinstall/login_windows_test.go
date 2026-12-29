package svcinstall

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func isolatedLoginTasks(t *testing.T) loginTasks {
	t.Helper()
	base := fmt.Sprintf(`Software\KanderTest-%d-%d`, os.Getpid(), time.Now().UnixNano())
	s := loginTasks{schtasks: schtasks{temp: t.TempDir(), user: "Test"}, runKey: base + `\Run`, definitions: base + `\Specs`}
	t.Cleanup(func() {
		for _, p := range []string{s.runKey, s.definitions, base} {
			if err := registry.DeleteKey(registry.CURRENT_USER, p); err != nil && !errors.Is(err, registry.ErrNotExist) {
				t.Error(err)
			}
		}
	})
	return s
}

func TestLoginTaskFallback(t *testing.T) {
	for _, k := range Kinds {
		t.Run(string(k), func(t *testing.T) {
			s := isolatedLoginTasks(t)
			dir := filepath.Join(t.TempDir(), "A & B")
			spec := Spec{Kind: k, Executable: filepath.Join(dir, "kander.exe"), ClientHome: dir, WorkDir: dir, LogPath: filepath.Join(dir, string(k)+".log"), Args: []string{string(k)}}
			if k == KindServer {
				spec.Args = append(spec.Args, "start", "--foreground", "--listen", "127.0.0.1:9876", "--data", dir)
			}
			ctx := t.Context()
			data, err := s.render(spec)
			if err != nil {
				t.Fatal(err)
			}
			creates := 0
			s.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
				if args[0] == "/Create" {
					creates++
					return []byte("denied"), &exec.ExitError{}
				}
				if args[0] != "/Query" {
					t.Fatal(args)
				}
				return []byte("ERROR: The system cannot find the file specified."), errors.New("missing")
			}
			if err := s.write(ctx, k, data); err != nil {
				t.Fatal(err)
			}
			want, err := loginCommand(spec)
			if err != nil || !strings.Contains(want, "--headless") {
				t.Fatalf("login: %s, %v", want, err)
			}
			if line, ok, err := loginValue(s.runKey, s.task(k)); err != nil || !ok || line != want {
				t.Fatalf("run %q: %v", line, err)
			}
			got, found, err := s.read(ctx, k)
			if err != nil || !found || !s.same(got, data) {
				t.Fatalf("read %q: %v", got, err)
			}
			if st, err := s.state(ctx, k); err != nil || !st.Loaded || ManagerAt(s.location(k)) != LoginManager {
				t.Fatalf("state %v: %v", st, err)
			}
			spec.ClientHome = filepath.Join(dir, "new")
			data, err = s.render(spec)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.write(ctx, k, data); err != nil || creates != 1 {
				t.Fatalf("update %v, creates %d", err, creates)
			}
			if err := s.remove(ctx, k); err != nil {
				t.Fatal(err)
			}
			if _, found, err := s.definition(k); err != nil || found {
				t.Fatalf("remaining definition: %v", err)
			}
		})
	}
}

func TestLoginTaskRefusesAmbiguousOwner(t *testing.T) {
	s := isolatedLoginTasks(t)
	ctx := t.Context()
	k := KindWorker
	s.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "/Create" {
			return nil, &exec.ExitError{}
		}
		return []byte("Access denied"), errors.New("denied")
	}
	if err := s.write(ctx, k, nil); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("query failure: %v", err)
	}
	if err := saveLoginValue(s.runKey, s.task(k), "other"); err != nil {
		t.Fatal(err)
	}
	if err := s.remove(ctx, k); err == nil {
		t.Fatal("removed foreign login")
	}
	if got, _, _ := loginValue(s.runKey, s.task(k)); got != "other" {
		t.Fatal("changed foreign login")
	}
}

func TestLoginTaskChineseQueryOutput(t *testing.T) {
	for _, tc := range []struct{ raw, msg string }{
		{"\xb4\xed\xce\xf3: \xcf\xb5\xcd\xb3\xd5\xd2\xb2\xbb\xb5\xbd\xd6\xb8\xb6\xa8\xb5\xc4\xce\xc4\xbc\xfe\xa1\xa3", "错误: 系统找不到指定的文件。"},
		{"\xb4\xed\xce\xf3: \xbe\xdc\xbe\xf8\xb7\xc3\xce\xca\xa1\xa3", "错误: 拒绝访问。"},
	} {
		out := decodeTaskError([]byte(tc.raw), 936)
		if !strings.HasSuffix(commandError("schtasks", []string{"/Query"}, out, errors.New("failed")).Error(), tc.msg) {
			t.Fatalf("query output %q", out)
		}
	}
}

func TestLoginTaskOrphanUninstall(t *testing.T) {
	s := isolatedLoginTasks(t)
	overrideMu.Lock()
	previous := override
	override = s
	overrideMu.Unlock()
	t.Cleanup(func() {
		overrideMu.Lock()
		override = previous
		overrideMu.Unlock()
	})
	for _, k := range Kinds {
		dir := t.TempDir()
		name := s.task(k)
		spec := Spec{Kind: k, Executable: filepath.Join(dir, "kander.exe"), Args: []string{string(k)}, WorkDir: dir, LogPath: filepath.Join(dir, string(k)+".log")}
		if k == KindServer {
			spec.Args = append(spec.Args, "start", "--foreground", "--data", dir)
		}
		text, err := encodeMarkerWithSchema(schtasksMarkerSchema, spec)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{"other", text + " extra", text} {
			if err := saveLoginValue(s.definitions, name, value); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if _, found, err := Lookup(ctx, k); err == nil || found {
				t.Fatal("missing Run value treated as active")
			}
			if _, err := Prepare(ctx, spec); err == nil {
				t.Fatal("silently restoring disabled service")
			}
			inst, found, err := LookupForRemoval(ctx, k)
			if value != text {
				if err == nil || found || Remove(ctx, k) == nil {
					t.Fatal("accepted foreign orphan")
				}
				if got, _, err := loginValue(s.definitions, name); got != value || err != nil {
					t.Fatal("foreign definition changed")
				}
				continue
			}
			if err != nil || !found || !inst.Managed || inst.Manager != LoginManager || !strings.Contains(inst.Location, s.definitions) {
				t.Fatalf("%+v %v", inst, err)
			}
			if err := Remove(ctx, k); err != nil {
				t.Fatal(err)
			}
			if _, found, err := s.definition(k); err != nil || found {
				t.Fatal("definition still present")
			}
		}
	}
}

func TestLoginTaskRestartRequiresSuccessfulPreflight(t *testing.T) {
	s := isolatedLoginTasks(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	k := KindServer
	dir := t.TempDir()
	spec := Spec{Kind: k, Executable: filepath.Join(dir, "registered.exe"), Args: []string{"server", "start", "--foreground"}, WorkDir: dir, LogPath: filepath.Join(dir, "server.log")}
	text, err := encodeMarkerWithSchema(schtasksMarkerSchema, spec)
	if err != nil {
		t.Fatal(err)
	}
	command, err := loginCommand(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveLoginValue(s.definitions, s.task(k), text); err != nil {
		t.Fatal(err)
	}
	if err := saveLoginValue(s.runKey, s.task(k), command); err != nil {
		t.Fatal(err)
	}
	mismatch := errors.New("unregistered executable")
	for _, failure := range []error{mismatch, nil} {
		checks := 0
		s.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
			checks++
			if name != exe || strings.Join(args, " ") != "service run --login server --check" {
				t.Fatalf("unexpected invocation %s %q", name, args)
			}
			return nil, failure
		}
		err := s.restart(t.Context(), k)
		if checks != 1 || errors.Is(err, ErrProtocolStop) != (failure == nil) || errors.Is(err, mismatch) != (failure != nil) {
			t.Fatalf("preflight %v, checks %d, restart %v", failure, checks, err)
		}
	}
}
