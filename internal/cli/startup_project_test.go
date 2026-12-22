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
	for _, name := range []string{"list", "show", "rename", "rebind"} {
		leaves[name] = &cobra.Command{Use: name}
		project.AddCommand(leaves[name])
	}
	leaves["list"].Flags().String("data", "", "")
	project.AddCommand(policy)
	policyShow := &cobra.Command{Use: "show"}
	policy.AddCommand(policyShow)

	for name, leaf := range leaves {
		testassert.False(t, skipsVersionRefresh(leaf), name)
		testassert.Eq(t, keepsEmptyOverlay(leaf), name == "list" || name == "show", name)
	}
	testassert.False(t, keepsEmptyOverlay(policyShow))
	testassert.False(t, skipsVersionRefresh(policyShow))
	testassert.NoErr(t, leaves["list"].Flags().Set("data", "/srv/kander"))
	testassert.True(t, skipsVersionRefresh(leaves["list"]))
}
