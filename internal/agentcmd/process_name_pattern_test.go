package agentcmd

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestAgentShowIncludesClaudeProcessNamePattern(t *testing.T) {
	var out, diag bytes.Buffer
	err := runShow("claude", true, &out, &diag)
	testassert.NoErr(t, err, "diag=%s", diag.String())
	var def config.AgentDefinition
	testassert.NoErr(t, json.Unmarshal(out.Bytes(), &def))
	testassert.Eq(t, def.ProcessName, "claude")
	testassert.Eq(t, def.ProcessNamePattern, `[0-9]+\.[0-9]+\.[0-9]+`)
}
