package cli_test

import (
	"slices"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/cli"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/install"
)

func commandNames(root *cobra.Command) []string {
	var names []string
	for _, c := range root.Commands() {
		names = append(names, c.Name())
	}
	return names
}

func TestStandardTreeIncludesWeb(t *testing.T) {
	root, err := cli.NewRoot(cli.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(commandNames(root), "web") {
		t.Fatalf("standard tree lacks web: %v", commandNames(root))
	}
	if _, err := cli.NewRoot(cli.Options{Commands: []*cobra.Command{{Use: "web"}}}); err == nil {
		t.Fatal("a host web command must collide with the built-in web command")
	}
}

func TestNoWebOmitsBuiltInAndAllowsHostCommand(t *testing.T) {
	root, err := cli.NewRoot(cli.Options{NoWeb: true})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(commandNames(root), "web") {
		t.Fatalf("NoWeb tree still has web: %v", commandNames(root))
	}
	ran := false
	host := &cobra.Command{Use: "web", Run: func(*cobra.Command, []string) { ran = true }}
	root, err = cli.NewRoot(cli.Options{NoWeb: true, Commands: []*cobra.Command{host}})
	if err != nil {
		t.Fatal(err)
	}
	if code := cli.Execute(root, []string{"my-kander", "web"}); code != 0 || !ran {
		t.Fatalf("host web ran = %t, exit = %d", ran, code)
	}
	again, err := cli.NewRoot(cli.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(commandNames(again), "web") {
		t.Fatal("NoWeb changed the global registration")
	}
}

func TestFailedNewRootLeavesProcessStateUnchanged(t *testing.T) {
	before := install.CurrentHostInstallPolicy()
	_, err := cli.NewRoot(cli.Options{
		NoWeb:    true,
		Commands: []*cobra.Command{{Use: "list"}},
		Install:  cli.InstallOptions{IgnoreHomebrewKander: true, NoServer: true, NoWorkerService: true},
	})
	if err == nil {
		t.Fatal("duplicate command accepted")
	}
	if after := install.CurrentHostInstallPolicy(); after != before {
		t.Fatalf("a failed NewRoot changed the install policy: %+v -> %+v", before, after)
	}
}

func TestEmbeddedTreeOmitsRetiredCommands(t *testing.T) {
	for _, noWeb := range []bool{false, true} {
		root, err := cli.NewRoot(cli.Options{NoWeb: noWeb})
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"orchestrate", "coordinator", "dispatch"} {
			if cmd, _, err := root.Find([]string{name}); err == nil && cmd != root {
				t.Errorf("retired command %s resolves with NoWeb=%v", name, noWeb)
			}
			code, _, stderr := commandtest.Capture(func() int { return cli.Execute(root, []string{"embedded", name}) })
			if code != 2 {
				t.Errorf("retired command %s with NoWeb=%v exited %d: %s", name, noWeb, code, stderr)
			}
		}
		for _, name := range []string{"start", "review", "notify", "resume", "subscribe", "deliver"} {
			if cmd, _, err := root.Find([]string{name}); err != nil || cmd.Name() != name {
				t.Fatalf("missing command %s with NoWeb=%v", name, noWeb)
			}
		}
	}
}
