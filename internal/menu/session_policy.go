package menu

import (
	"bytes"
	"encoding/json"
	"strconv"

	"github.com/dualface/kander/v2/internal/config"
)

type sessionPolicy struct {
	bound      bool
	base       config.PolicySnapshot
	baseValues config.PolicyValues
	edited     config.PolicyValues
	newer      uint64
}

func (s *Session) AttachPolicy(snapshot config.PolicySnapshot) (changedUnderEdits bool) {
	s.policy.bound = true
	if s.PolicyDirty() {
		if snapshot.Epoch != s.policy.base.Epoch || snapshot.Revision > s.policy.base.Revision {
			s.policy.newer = snapshot.Revision
			return true
		}
		return false
	}
	s.ResetPolicy(snapshot)
	return false
}

func (s *Session) ResetPolicy(snapshot config.PolicySnapshot) {
	s.policy.bound = true
	s.policy.newer = 0
	wasBacked := s.PolicyBacked()
	s.policy.base = config.PolicySnapshot{}
	s.policy.baseValues, s.policy.edited = config.PolicyValues{}, config.PolicyValues{}
	if wasBacked && s.EditingOverlay() {
		_ = s.rebuildOverlayConfig()
	}
	if snapshot.Revision == 0 {
		return
	}
	values, _, err := config.ReadPolicyValues(snapshot.Values)
	if err != nil {
		return
	}
	s.policy.base, s.policy.baseValues = snapshot, values
	s.policy.edited = clonePolicyValues(values)
	s.showPolicy()
}

func (s *Session) AcceptPolicyWrite(written config.PolicySnapshot) {
	edited, backed := s.policy.edited, s.PolicyBacked()
	s.ResetPolicy(written)
	if backed && s.PolicyBacked() {
		s.policy.edited = edited
		s.showPolicy()
	}
}

func (s *Session) PolicyBacked() bool {
	return s != nil && s.policy.base.Revision > 0
}

func (s *Session) PolicyRevision() uint64 {
	if s == nil {
		return 0
	}
	return s.policy.base.Revision
}

func (s *Session) PolicyDirty() bool {
	if !s.PolicyBacked() {
		return false
	}

	edited, editedErr := json.Marshal(s.policy.edited)
	base, baseErr := json.Marshal(s.policy.baseValues)
	return editedErr != nil || baseErr != nil || !bytes.Equal(edited, base)
}

func (s *Session) PolicyChangedOnServer() uint64 {
	if s == nil {
		return 0
	}
	return s.policy.newer
}

func (s *Session) PolicyWrite() (uint64, json.RawMessage, error) {
	values, err := config.MergePolicyValues(s.policy.base.Values, s.policy.edited)
	return s.policy.base.Revision, values, err
}

func (s *Session) PolicyLabel(path ...string) string {
	if !s.EditingOverlay() || !s.policy.bound || !isPolicyPath(path) {
		return ""
	}
	if s.PolicyBacked() {
		return config.Text("tui.policy_source", strconv.FormatUint(s.policy.base.Revision, 10))
	}
	return config.Text("tui.policy_unset_hint")
}

func isPolicyPath(path []string) bool {
	if len(path) == 0 {
		return false
	}
	switch path[0] {
	case config.PolicyKeyAgentLanguage, config.PolicyKeyReviewStages:
		return true
	case config.PolicyKeyGit:
		return len(path) == 2 && path[1] == "branch_mode"
	case config.PolicyKeyIssue:
		return len(path) == 2 && path[1] == "result_on_done"
	}
	return false
}

func (s *Session) policyEdit(apply func(*config.Config)) bool {
	if !s.EditingOverlay() || !s.PolicyBacked() {
		return false
	}
	apply(s.Config)
	s.policy.edited = config.PolicyValuesOf(s.Config)
	return true
}

func (s *Session) setConfig(cfg *config.Config) {
	s.Config = cfg
	s.showPolicy()
}

func (s *Session) showPolicy() {
	if s.EditingOverlay() && s.PolicyBacked() && s.Config != nil {
		s.policy.edited.ApplyTo(s.Config)
	}
}

func clonePolicyValues(v config.PolicyValues) config.PolicyValues {
	cfg := &config.Config{}
	v.ApplyTo(cfg)
	return config.PolicyValuesOf(cfg)
}

func setReviewStage(cfg *config.Config, scale, role, mode string) {
	if cfg.ReviewStages == nil {
		cfg.ReviewStages = map[string]map[string]string{}
	}
	if cfg.ReviewStages[scale] == nil {
		cfg.ReviewStages[scale] = map[string]string{}
	}
	cfg.ReviewStages[scale][role] = mode
}
