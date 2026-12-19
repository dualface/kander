package remote

import (
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
)

type scheduledHandoff struct {
	SharedExecution
	Order         string           `json:"order"`
	Authorization string           `json:"authorization"`
	Attempt       string           `json:"attempt"`
	StagePath     string           `json:"stage_path,omitempty"`
	To            string           `json:"to"`
	Tip           string           `json:"tip"`
	Stage         api.HandoffStage `json:"stage"`
	Proof         string           `json:"proof,omitempty"`
}

func (s *SharedHost) queueHandoff(run sharedRun, to, path string) error {
	root, err := s.LocalDataRoot()
	if err != nil {
		return err
	}
	base := filepath.Join(root, "handoff-"+run.ExecutionID+".json")
	if path != base && (!strings.HasPrefix(path, base+".") || !api.ValidIdentity(strings.TrimPrefix(path, base+"."))) || to == "" || run.Request.StartOrderID == "" || run.Request.AuthorizationID == "" || run.Phase != "drained" || run.DrainProof == "" {
		return sharedConflict()
	}
	stage, err := readJSON[api.HandoffStage](s.Home, path)
	if err != nil || !stage.Valid() {
		return errors.Join(err, sharedConflict())
	}
	pending := scheduledHandoff{SharedExecution: run.SharedExecution, Order: run.Request.StartOrderID, Authorization: run.Request.AuthorizationID, Attempt: run.Attempt, To: to, Tip: run.Tip, Stage: stage}
	if path != base {
		pending.StagePath = filepath.Base(path)
	}
	pending.Proof = s.subject(run).Sign(s.key, "scheduled-handoff", run.Attempt, pending)
	dir := filepath.Join(root, "scheduled-handoffs")
	if err := fs.EnsurePrivateDirectory(s.Home, dir, true); err != nil {
		return err
	}
	marker := filepath.Join(dir, run.ExecutionID+".json")
	if err := writePrivateJSON(s.Home, marker, pending); err != nil {
		return err
	}
	return fs.SyncFile(s.Home, marker)
}

func PendingScheduledHandoffs(home string, reg ProjectRegistration) ([]string, error) {
	return pendingMarkers(home, reg, "scheduled-handoffs")
}
func pendingMarkers(home string, reg ProjectRegistration, subdir string) ([]string, error) {
	dir := filepath.Join(home, "projects", projectNamespace(reg.ServerURL, api.ProjectID(reg.Project)), subdir)
	items, err := fs.ListDirectory(home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, item := range items {
		if id, ok := strings.CutSuffix(item.Name, ".json"); ok && item.Kind == fs.KindFile && api.ValidIdentity(id) {
			out = append(out, id)
		}
	}
	return out, nil
}

func (s *SharedHost) SubmitScheduledHandoff(ctx context.Context, id string) error {
	if !api.ValidIdentity(id) || s.Client.Protocol() < api.ScheduleProtocolVersion {
		return sharedConflict()
	}
	root, err := s.LocalDataRoot()
	if err != nil {
		return err
	}
	marker := filepath.Join(root, "scheduled-handoffs", id+".json")
	pending, ok, err := readJSONIfExists[scheduledHandoff](s.Home, marker)
	if err != nil || !ok {
		return err
	}
	proof := pending.Proof
	pending.Proof = ""
	subject := s.subject(sharedRun{SharedExecution: pending.SharedExecution})
	if pending.ExecutionID != id || !subject.Verify(s.key.Public().(ed25519.PublicKey), "scheduled-handoff", pending.Attempt, pending, proof) {
		return sharedConflict()
	}
	if _, err := s.submitHandoff(ctx, pending.SharedExecution, pending.Stage, &pending); err != nil {
		return err
	}
	name := "handoff-" + id + ".json"
	if pending.StagePath != "" {
		if !strings.HasPrefix(pending.StagePath, name+".") || filepath.Base(pending.StagePath) != pending.StagePath {
			return sharedConflict()
		}
		name = pending.StagePath
	}
	if _, err := fs.RemoveRegularFileIfExists(s.Home, filepath.Join(root, name)); err != nil {
		return err
	}
	_, err = fs.RemoveRegularFileIfExists(s.Home, marker)
	return err
}
