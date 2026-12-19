package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
)

type HandoffStopWriteProof struct {
	ServerURL      string    `json:"server_url"`
	ProjectID      string    `json:"project_id"`
	TaskID         string    `json:"task_id"`
	ToTaskID       string    `json:"to_task_id"`
	FromGeneration uint64    `json:"from_generation"`
	HostClientID   string    `json:"host_client_id"`
	WorktreeID     string    `json:"worktree_id"`
	HandoffCommit  string    `json:"handoff_commit"`
	Token          string    `json:"token"`
	SavedAt        time.Time `json:"saved_at"`
}

func handoffProofPath(home, serverURL, projectID, taskID string) string {
	sum := sha256.Sum256([]byte(serverURL))
	return filepath.Join(home, "handoff-stop-write-proofs", hex.EncodeToString(sum[:8]), projectID, taskID+".json")
}

func WriteHandoffStopWriteProof(home string, proof HandoffStopWriteProof) error {
	if proof.ServerURL == "" || !api.ValidIdentity(proof.ProjectID) || !api.ValidIdentity(proof.TaskID) || !api.ValidIdentity(proof.HostClientID) || proof.FromGeneration == 0 || proof.Token == "" {
		return errors.New("incomplete handoff stop-write proof")
	}
	if proof.SavedAt.IsZero() {
		proof.SavedAt = time.Now().UTC()
	}
	path := handoffProofPath(home, proof.ServerURL, proof.ProjectID, proof.TaskID)
	if err := fs.EnsurePrivateDirectory(home, filepath.Dir(path), true); err != nil {
		return err
	}
	if err := writePrivateJSON(home, path, proof); err != nil {
		return err
	}
	return fs.SyncFile(home, path)
}

func ReadHandoffStopWriteProof(home, serverURL, projectID, taskID string) (HandoffStopWriteProof, bool, error) {
	if serverURL == "" || !api.ValidIdentity(projectID) || !api.ValidIdentity(taskID) {
		return HandoffStopWriteProof{}, false, nil
	}
	return readJSONIfExists[HandoffStopWriteProof](home, handoffProofPath(home, serverURL, projectID, taskID))
}

func RemoveHandoffStopWriteProof(home, serverURL, projectID, taskID string) error {
	if serverURL == "" || !api.ValidIdentity(projectID) || !api.ValidIdentity(taskID) {
		return nil
	}
	err := os.Remove(handoffProofPath(home, serverURL, projectID, taskID))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
