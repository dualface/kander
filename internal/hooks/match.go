package hooks

import (
	"fmt"
	"slices"

	"github.com/dualface/kander/v2/api"
)

// Matches reports whether ev triggers def on serverKey, returning a diagnostic
// reason suitable for dry-run inspection (such as kander hook test).
func Matches(def Definition, serverKey string, ev api.Event) (bool, string) {
	if !def.IsEnabled() {
		return false, "hook is disabled"
	}
	if def.IsIgnoreSelf() && ev.Source == "hook:"+def.Name {
		return false, fmt.Sprintf("ignored self-originated event from %q", ev.Source)
	}
	maxHop := def.EffectiveMaxHop()
	if ev.Hop >= maxHop {
		return false, fmt.Sprintf("event hop %d reached max_hop %d", ev.Hop, maxHop)
	}
	if ev.Source != "" && slices.Contains(def.Match.ExcludeSources, ev.Source) {
		return false, fmt.Sprintf("event source %q is excluded by match.exclude_sources", ev.Source)
	}
	if len(def.Match.Events) == 0 {
		return false, "match.events is empty"
	}
	if !api.MatchEventType(ev.Type, def.Match.Events) {
		return false, fmt.Sprintf("event type %q did not match match.events", ev.Type)
	}
	if len(def.Match.Servers) > 0 {
		normKey := NormalizeServerKey(serverKey)
		matched := slices.ContainsFunc(def.Match.Servers, func(candidate string) bool {
			return NormalizeServerKey(candidate) == normKey
		})
		if !matched {
			return false, fmt.Sprintf("server %q did not match match.servers", serverKey)
		}
	}
	if len(def.Match.Projects) > 0 {
		if ev.ProjectID == "" && ev.ProjectName == "" {
			return false, "event has no project for match.projects"
		}
		matched := (ev.ProjectID != "" && slices.Contains(def.Match.Projects, ev.ProjectID)) ||
			(ev.ProjectName != "" && slices.Contains(def.Match.Projects, ev.ProjectName))
		if !matched {
			return false, fmt.Sprintf("event project (%q / %q) did not match match.projects", ev.ProjectID, ev.ProjectName)
		}
	}
	if len(def.Match.States) > 0 {
		if ev.State == "" || !slices.Contains(def.Match.States, ev.State) {
			return false, fmt.Sprintf("event state %q did not match match.states", ev.State)
		}
	}
	if len(def.Match.PrevStates) > 0 {
		if ev.PrevState == "" || !slices.Contains(def.Match.PrevStates, ev.PrevState) {
			return false, fmt.Sprintf("event prev_state %q did not match match.prev_states", ev.PrevState)
		}
	}
	return true, "matched"
}
