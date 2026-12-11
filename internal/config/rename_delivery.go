package config

import (
	"slices"
	"strings"
	"unicode"
)

// RenameDelivery describes the screens around an interactive client's rename
// command. It is separate from baseline prompt delivery so that disabling
// rename restores the original launch policy without changing any arguments.
type RenameDelivery struct {
	// Ready is still validated so older definitions keep loading, but no
	// launch reads it: readiness for a rename comes from the agent state the
	// terminal reports, never from composer text.
	Ready     *PromptReady    `json:"ready,omitempty"`
	Blocked   []PromptBlocked `json:"blocked,omitempty"`
	Complete  string          `json:"complete,omitempty"`
	AfterArgv bool            `json:"after_argv,omitzero"`
}

func validRenameCommand(value string) bool {
	return value == "" || (strings.Contains(value, "{name}") &&
		!strings.ContainsFunc(value, func(r rune) bool {
			return unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) ||
				unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
		}))
}

func validateRenameDelivery(name string, delivery *RenameDelivery) error {
	if delivery == nil {
		return nil
	}
	field := invalidDeliveryReadiness(delivery.Ready, delivery.Blocked)
	if field == "" && delivery.Complete != "" &&
		(!validAgentText(delivery.Complete) || compileDeliveryPattern(strings.ReplaceAll(delivery.Complete, "{name}", "example")) != nil) {
		field = "complete"
	}
	if field != "" {
		return agentDefinitionError(name, Text("config.agent_rename_delivery", field))
	}
	return nil
}

func cloneRenameDelivery(src *RenameDelivery) *RenameDelivery {
	if src == nil {
		return nil
	}
	out := *src
	if src.Ready != nil {
		ready := *src.Ready
		out.Ready = &ready
	}
	out.Blocked = slices.Clone(src.Blocked)
	return &out
}
