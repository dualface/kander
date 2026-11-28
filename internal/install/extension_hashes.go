package install

import "slices"

const (
	// piGlobalExtensionRelative is the home-relative path of the pi rules extension
	// earlier Kander releases installed; globalAgentTarget maps it onto pi's resolved
	// config directory (PI_CODING_AGENT_DIR or agents.pi.config_dir).
	piGlobalExtensionRelative = ".pi/agent/extensions/kander-rules.ts"
	// piProjectExtensionRelative is the project-relative path of the pi rules extension
	// retired project installs wrote.
	piProjectExtensionRelative = ".pi/extensions/kander-rules.ts"
)

// previousExtensionHashes lists SHA-256 digests of the pi rules-extension
// payloads shipped by earlier Kander releases, in the order they shipped.
// Legacy cleanup and uninstall remove only files matching a released digest;
// locally edited files stay untouched and are reported.
var previousExtensionHashes = []string{
	// kander-extension-version 1: resolved a project .kander/rules/ before the global root.
	"c5c09cbbc002632ca2ebfde1f24e9601505c199d9462803446a431d7ba352222",
	// kander-extension-version 2: final embedded pi rules extension before Kander stopped writing agent directories.
	"22ef440b91d7af4e064743bdf01576e7e47e6d9e9a4562936cd60c23d9054ff6",
}

func isPreviousExtensionVersion(digest string) bool {
	return slices.Contains(previousExtensionHashes, digest)
}
