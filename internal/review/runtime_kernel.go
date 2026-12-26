package review

import (
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"reflect"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientreviewruntime"
)

// A runtime belongs to one lock acquisition. Durability comes from the
// server run and the pending file, never from this in-memory projection.
type reviewRuntime struct {
	state     clientreviewruntime.State
	inputHash string
}

func (r *reviewRuntime) step(event clientreviewruntime.Event) error {
	if r == nil {
		return archiveError("review writer lock required")
	}
	next, ok := clientreviewruntime.Step(r.state, event, clientreviewruntime.Params{})
	if !ok {
		return archiveError("review runtime transition refused")
	}
	r.state = next
	return nil
}

func validWriterSecret(secret string) bool {
	data, err := hex.DecodeString(secret)
	return err == nil && len(data) == 32
}

func runtimeHash(input board.ReviewInput) string {
	// The input consists solely of JSON value types.
	data, err := json.Marshal(input)
	if err != nil {
		return ""
	}
	return board.ReviewDigest(data)
}

func (r *reviewRuntime) matches(run board.ReviewRun) bool {
	return r != nil && r.inputHash != "" && r.inputHash == runtimeHash(run.ReviewInput)
}

func allReviewMembersPublished(run board.ReviewRun) bool {
	for _, id := range run.TaskIDs {
		if !run.Published[id] {
			return false
		}
	}
	return len(run.TaskIDs) != 0
}

func openReviewPhase(phase string) bool {
	switch phase {
	case "prepared", "launching", "running", "collecting", "cleaning":
		return true
	}
	return false
}

func (s *remoteReviewStore) prepared(input board.ReviewInput, result board.ReviewPreparation) error {
	run := result.Run
	id := input.RunID
	matching := run.RunID == id && run.BatchID == input.BatchID && run.Role == input.Role && reflect.DeepEqual(run.TaskIDs, input.TaskIDs)
	writer := validWriterSecret(s.writers[id])
	var event clientreviewruntime.Event = clientreviewruntime.Prepare{Writer: writer, Matching: matching, OpenRun: openReviewPhase(run.Phase)}
	if run.Phase == "finalized" {
		event = clientreviewruntime.RestoreFinal{Writer: writer, Matching: matching, Finalized: true, Fresh: result.Fresh}
	}
	r := s.runtimes[id]
	if err := r.step(event); err != nil {
		return err
	}
	r.inputHash = runtimeHash(run.ReviewInput)
	return nil
}

func (s *remoteReviewStore) pendingPath(id string) string {
	return filepath.Join(s.root, id, "pending-finalization.json")
}

// Freeze once or replay exactly the pending request. In particular a second
// report cannot replace a request whose response was lost.
func (s *remoteReviewStore) pendingRequest(run board.ReviewRun, report []byte) (api.ReviewFinalize, error) {
	id := run.RunID
	r := s.runtimes[id]
	writer := validWriterSecret(s.writers[id])
	var request api.ReviewFinalize
	if !r.matches(run) {
		return request, archiveError("pending finalization identity conflict")
	}
	path := s.pendingPath(id)
	data, found, err := fs.ReadRegularFileIfExists(s.root, path)
	if err != nil {
		return request, err
	}
	if found {
		if err := json.Unmarshal(data, &request); err != nil {
			return request, err
		}
		err := r.step(clientreviewruntime.Replay{Writer: writer, SameInput: reflect.DeepEqual(request.Run.ReviewInput, run.ReviewInput), Recovering: report == nil && run.ExecutionStatus == "interrupted"})
		return request, err
	}
	next := *r
	if err := next.step(clientreviewruntime.Freeze{Writer: writer, SameInput: r.matches(run), ExistsFile: found}); err != nil {
		return request, err
	}
	dir, err := s.staging(id)
	if err != nil {
		return request, err
	}
	request = api.ReviewFinalize{Run: run, Report: report}
	for _, name := range []string{"output.raw", "stdout.log", "error.log", board.ReviewProcessEvidence} {
		data, found, err := fs.ReadRegularFileIfExists(s.root, filepath.Join(dir, name))
		if err != nil {
			return request, err
		}
		if found {
			request.Files = append(request.Files, api.ReviewArtifact{Name: name, Data: data, Digest: board.ReviewDigest(data)})
		}
	}
	data, err = json.Marshal(request)
	if err != nil {
		return request, err
	}
	if err := fs.WriteTextAtomic(s.root, path, string(data), false); err != nil {
		return request, err
	}
	*r = next
	return request, nil
}

func archiveAllows(phase clientreviewruntime.Phase, event clientreviewruntime.Event) bool {
	_, ok := clientreviewruntime.Step(clientreviewruntime.State{Phase: phase}, event, clientreviewruntime.Params{})
	return ok
}
