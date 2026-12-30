package cli

import (
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestProjectCommandsStartupRules(t *testing.T) {
	root := &cobra.Command{Use: "kander"}
	project, policy := &cobra.Command{Use: "project"}, &cobra.Command{Use: "policy"}
	root.AddCommand(project)
	leaves := map[string]*cobra.Command{}
	for _, name := range []string{"list", "show", "rename", "rebind", "set-server"} {
		leaves[name] = &cobra.Command{Use: name}
		project.AddCommand(leaves[name])
	}
	leaves["list"].Flags().String("data", "", "")
	project.AddCommand(policy)
	for _, name := range []string{"show", "init", "set"} {
		leaves["policy "+name] = &cobra.Command{Use: name}
		policy.AddCommand(leaves["policy "+name])
	}

	for name, leaf := range leaves {
		reads := name == "list" || name == "show" || name == "policy show"
		testassert.Eq(t, skipsVersionRefresh(leaf), !reads, name)
		testassert.True(t, keepsEmptyOverlay(leaf), name)
	}
	testassert.NoErr(t, leaves["list"].Flags().Set("data", "/srv/kander"))
	testassert.True(t, skipsVersionRefresh(leaves["list"]))
}
