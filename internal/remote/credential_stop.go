package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
)

// StopTarget identifies the process incarnation or terminal session a worker must stop.
func (c Credential) StopTarget() string {
	window, session := c.Window, c.Session
	if c.AgentPID > 0 {
		window, session = "", ""
	}
	material, _ := json.Marshal(struct {
		PID                          int
		Start, Boot, Window, Session string
	}{c.AgentPID, c.AgentStart, c.BootID, window, session})
	hash := sha256.Sum256(material)
	return hex.EncodeToString(hash[:])
}

// StopUnfinished reports a lost execution whose current stop target has no saved attempt.
func (c Credential) StopUnfinished() bool {
	return c.Lost && (c.AgentPID != 0 || c.Window != "" && c.Session != "") && !slices.Contains(c.StopAttempts, c.StopTarget())
}
