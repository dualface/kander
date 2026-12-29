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
			if line, ok, err := loginValue(s.runKey, s.task(k)); err != nil || !ok || line != loginCommand(spec) {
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
