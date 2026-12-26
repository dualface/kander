package terminal

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

const programStatusError = "error"

func programStatusFacts(facts PaneFacts, app string) PaneFacts {
	facts.ProgramStatus = true
	facts.AgentApp = app
	if facts.AgentStatus == programStatusError {
		facts.AgentStatus, facts.AgentStatusReason = "blocked", programStatusError
	}
	return facts
}

type AgentMatch int

const (
	AgentMatches AgentMatch = iota
	AgentDiffers
	AgentUndecided
	AgentUnreported
)

func (f PaneFacts) MatchAgent(agent string) AgentMatch { return f.MatchAgentWith(agent, nil) }

func (f PaneFacts) MatchAgentWith(agent string, lookup config.AgentLookup) AgentMatch {
	if !f.ProgramStatus {
		if f.Agent == agent {
			return AgentMatches
		}
		return AgentDiffers
	}
	definition, err := lookup.Agent(agent)
	if err != nil {
		return AgentUndecided
	}
	app, reports := config.ProgramStatusApp(definition)
	switch {
	case !reports && f.AgentApp == "":
		return AgentUnreported
	case !reports:
		return AgentDiffers
	case f.AgentApp == "":
		return AgentUndecided
	case app == f.AgentApp:
		return AgentMatches
	}
	return AgentDiffers
}

func (f PaneFacts) ReportedAgent() string { return cmp.Or(f.Agent, f.AgentApp) }

const labelNameLimit = 23

func LabelName(label string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(label) {
		if b.Len() >= labelNameLimit {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ':
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		}
	}
	var suffix [4]byte
	_, _ = rand.Read(suffix[:])
	name := strings.Trim(b.String(), "-")
	if name == "" {
		name = "kander"
	}
	return name + "-" + hex.EncodeToString(suffix[:])
}
