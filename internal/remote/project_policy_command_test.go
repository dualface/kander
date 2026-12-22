package remote_test

import (
	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/remote"
)

func policyCommand() *cobra.Command {
	group := remote.NewProjectCommand(nil)
	for _, c := range group.Commands() {
		if c.Name() == "policy" {
			group.RemoveCommand(c)
			return c
		}
	}
	return nil
}
