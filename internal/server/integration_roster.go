package server

import (
	"encoding/hex"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
)

const (
	rosterKindPublication = "publication"
	rosterKindIntegration = "integration"
)

func rosterAllows(event rosterassembly.Event) bool {
	_, ok := rosterassembly.Step(rosterassembly.State{}, event, rosterassembly.Params{MaxCount: api.RosterPartLimit + 1})
	return ok
}

func validRosterDigest(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
