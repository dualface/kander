package launch

import (
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

// The binding is an instance fact, including when this checkout has an origin.
func localRepositoryPrompt(binding string) string {
	if !api.IsLocalRemote(binding) {
		return ""
	}
	return "\n\n" + config.Text("launch.local_repository_prompt") + "\n"
}
