package review

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
)

type remoteReviewStore struct {
	session *remote.Session
	root    string
	// writers holds the private writer secret of each run this store locked. A combined review
	// locks two runs on one store, so each run keeps its own secret.
	writers map[string]string
	// decisions are the --requirement-decision values: the decision record
	// that justifies each role the project policy requires but the
	// requirements of a new batch mark N/A.
	decisions map[string]string
}

// setRequirementDecisions takes the --requirement-decision values for the
// prepare request of a run that creates its batch.
func (s *remoteReviewStore) setRequirementDecisions(decisions map[string]string) {
	s.decisions = decisions
}

func newRemoteReviewStore(session *remote.Session) (*remoteReviewStore, error) {
	root, err := session.LocalDataRoot()
	if err != nil {
		return nil, err
	}
	root = filepath.Join(root, "review-runtime")
	if err := fs.EnsurePrivateDirectory(session.Home, root, true); err != nil {
		return nil, err
	}
	return &remoteReviewStore{session: session, root: root}, nil
}
func (s *remoteReviewStore) Root() string { return s.root }
func (s *remoteReviewStore) Lock(id string) (func() error, error) {
	if !board.ValidReviewID(id) {
		return nil, archiveError("run identity")
	}
	// The stable lock beside the run directory comes first: kander gc takes
	// it too and removes the run directory, never this file, while it holds
	// it. A process waiting here therefore finds the directory as the gc left
	// it, never one whose path another process recreated.
	stableFile, err := fs.OpenLockFile(s.root, filepath.Join(s.root, id+".lock"))
	if err != nil {
		return nil, err
	}
	stable, err := fs.LockExclusive(stableFile)
	if err != nil {
		return nil, errors.Join(err, stableFile.Close())
	}
	releaseStable := func() error { return errors.Join(stable.Unlock(), stableFile.Close()) }
	dir := filepath.Join(s.root, id)
	if err := fs.EnsurePrivateDirectory(s.root, dir, true); err != nil {
		return nil, errors.Join(err, releaseStable())
	}
	file, err := fs.OpenLockFile(s.root, filepath.Join(dir, "runtime.lock"))
	if err != nil {
		return nil, errors.Join(err, releaseStable())
	}
	lock, err := fs.LockExclusive(file)
	if err != nil {
		return nil, errors.Join(err, file.Close(), releaseStable())
	}
	unlock := func() error { return errors.Join(lock.Unlock(), file.Close(), releaseStable()) }
	secretPath := filepath.Join(dir, "writer-secret")
	data, found, err := fs.ReadRegularFileIfExists(s.root, secretPath)
	if err == nil && !found {
		secret := make([]byte, 32)
		if _, err = rand.Read(secret); err == nil {
			data = []byte(hex.EncodeToString(secret))
			err = fs.WriteTextAtomic(s.root, secretPath, string(data), false)
		}
	}
	if err == nil && len(data) != 64 {
		err = archiveError("damaged private review writer")
	}
	if err != nil {
		return nil, errors.Join(err, unlock())
	}
	if s.writers == nil {
		s.writers = map[string]string{}
	}
	s.writers[id] = string(data)
	return unlock, nil
}
func (s *remoteReviewStore) Lookup(id string) (board.ReviewRun, bool, error) {
	run, err := s.Run(id)
	if api.IsCode(err, api.CodeNotFound) {
		return run, false, nil
	}
	return run, err == nil, err
}
func (s *remoteReviewStore) Run(id string) (board.ReviewRun, error) {
	var value board.ReviewRun
	raw, err := s.session.Project.ReviewResource(context.Background(), "runs", id)
	if err == nil {
		err = json.Unmarshal(raw, &value)
	}
	return value, err
}
func (s *remoteReviewStore) Batch(id string) (board.ReviewBatch, error) {
	var value board.ReviewBatch
	raw, err := s.session.Project.ReviewResource(context.Background(), "batches", id)
	if err == nil {
		err = json.Unmarshal(raw, &value)
	}
	return value, err
}
func (s *remoteReviewStore) Snapshot(id string) (board.Snapshot, error) {
	value, err := s.session.Project.Show(context.Background(), id)
	if err != nil {
		return board.Snapshot{}, err
	}
	kind, sizeErr := board.CardTextSize(value.Text)
	if sizeErr != nil {
		kind = "invalid"
	}
	return board.Snapshot{Entry: board.Entry{TaskID: id, State: value.State, Kind: kind}, Text: value.Text, Revision: value.Revision, OperationID: value.OperationID}, nil
}

// AdvanceBatch advances a planned batch with the authority of every plan member, as the
// advance action of `kander review` does.
func (s *remoteReviewStore) AdvanceBatch(request board.ReviewBatchAdvance) error {
	ctx := context.Background()
	batch, err := s.Batch(request.BatchID)
	if err != nil {
		return err
	}
	var plan board.ReviewPlan
	if err := readRemoteResource(ctx, s.session, "plans", batch.PlanID, &plan); err != nil {
		return err
	}
	proof, err := s.session.ReviewAuthority(ctx, "review-advance", request, plan.TaskIDs)
	if err != nil {
		return err
	}
	_, err = s.session.Project.ReviewAction(ctx, client.NewKey(), "advance", request, proof)
	return err
}

// Authorize obtains the authority a prepare of input needs, holder confirmation included, and
// writes no run. A later Prepare of the same input finds the authority already given.
func (s *remoteReviewStore) Authorize(input board.ReviewInput, requirements map[string]string, advance *board.ReviewAdvance, originals map[string][]byte, version string) error {
	_, _, err := s.prepareAuthority(input, requirements, advance, originals, version)
	return err
}

func (s *remoteReviewStore) Prepare(input board.ReviewInput, requirements map[string]string, advance *board.ReviewAdvance, originals map[string][]byte, version string) (board.ReviewRun, bool, error) {
	request, proof, err := s.prepareAuthority(input, requirements, advance, originals, version)
	if err != nil {
		return board.ReviewRun{}, false, err
	}
	// The holders confirmed the request without a policy revision, which is
	// not part of the run identity; it goes only on the wire, on the frozen
	// payload of a joint publication too. A run that creates its batch is
	// refused while the revision is stale: the policy is refreshed and the
	// same key sent once more.
	ctx, key := context.Background(), client.NewKey()
	var raw json.RawMessage
	err = s.session.WithCurrentPolicy(ctx, func(revision uint64, _ string) error {
		request.PolicyRevision = revision
		sent, sendErr := proof.WithPolicyRevision(revision)
		if sendErr != nil {
			return sendErr
		}
		raw, sendErr = s.session.Project.ReviewRuntime(ctx, key, request.Input.RunID, "prepare", request, sent)
		return sendErr
	}, nil)
	var result board.ReviewPreparation
	if err == nil {
		err = json.Unmarshal(raw, &result)
	}
	return result.Run, result.Fresh, err
}

// prepareAuthority builds the prepare request of input and obtains its authority: the proof of
// the caller's own claim, a coordinator write, or the confirmation of every holder.
func (s *remoteReviewStore) prepareAuthority(input board.ReviewInput, requirements map[string]string, advance *board.ReviewAdvance, originals map[string][]byte, version string) (api.ReviewPrepare, *client.Claim, error) {
	input.CWD = "project:" + s.session.Info.ID
	request := api.ReviewPrepare{Input: input, Requirements: requirements, RequirementDecisions: s.decisions, Advance: advance, Originals: originals, Version: version, WriterHash: board.ReviewDigest([]byte(s.writers[input.RunID]))}
	ids := input.TaskIDs
	if batch, err := s.Batch(input.BatchID); err == nil && batch.PlanID != "" {
		raw, err := s.session.Project.ReviewResource(context.Background(), "plans", batch.PlanID)
		if err != nil {
			return request, nil, err
		}
		var plan board.ReviewPlan
		if err := json.Unmarshal(raw, &plan); err != nil {
			return request, nil, err
		}
		ids = plan.TaskIDs
	}
	// The run may exist from a client of another version, which keyed its joint
	// publication by that version.
	var recorded string
	if existing, found, err := s.Lookup(input.RunID); err != nil {
		return request, nil, err
	} else if found {
		recorded = existing.KanderVersion
	}
	proof, err := s.session.PrepareReviewAuthority(context.Background(), request, ids, recorded)
	if err != nil {
		return request, nil, awaitingRun(input.RunID, err)
	}
	if proof == nil {
		proof = &client.Claim{}
	}
	proof.ReviewWriter = s.writers[input.RunID]
	return request, proof, nil
}

// awaitingRun names the run in a wait for holder confirmation. A review that
// is started again without its run ID makes a new run with new material, which
// the holders must confirm again; only the same ID resumes this one.
func awaitingRun(run string, err error) error {
	var pending *remote.ConfirmationPending
	if !errors.As(err, &pending) {
		return err
	}
	return &api.Error{Code: pending.Cause.Code, Message: config.Text("remote.review_run_confirmation_pending", run, pending.Cause.Message)}
}
func (s *remoteReviewStore) Staging(id string) (string, error) {
	if !board.ValidReviewID(id) {
		return "", archiveError("run identity")
	}
	dir := filepath.Join(s.root, id, "staging")
	if err := fs.EnsurePrivateDirectory(s.root, dir, true); err != nil {
		return "", err
	}
	for _, name := range []string{"output.raw", "stdout.log", "error.log"} {
		path := filepath.Join(dir, name)
		if _, exists, err := fs.ReadRegularFileIfExists(s.root, path); err != nil {
			return "", err
		} else if !exists {
			if err := fs.WriteTextAtomic(s.root, path, "", false); err != nil {
				return "", err
			}
		}
	}
	return dir, nil
}
func (s *remoteReviewStore) runtime(run, action string, payload any, out any) error {
	raw, err := s.session.Project.ReviewRuntime(context.Background(), client.NewKey(), run, action, payload, &client.Claim{ReviewWriter: s.writers[run]})
	if err == nil && out != nil {
		err = json.Unmarshal(raw, out)
	}
	return err
}
func (s *remoteReviewStore) Update(run board.ReviewRun) error {
	return s.runtime(run.RunID, "update", run, nil)
}

const artifactRequestLimit = 32 << 20 // Mirrors internal/server maxBody.

type artifactTooLargeError struct {
	name                          string
	rawBytes, requestBytes, limit int
}

func (e *artifactTooLargeError) Error() string {
	return fmt.Sprintf("%s: %d raw bytes, %d request bytes exceed the %d-byte limit",
		e.name, e.rawBytes, e.requestBytes, e.limit)
}

func (s *remoteReviewStore) Artifact(id, name string, data []byte) error {
	payload := api.ReviewArtifact{Name: name, Data: data, Digest: board.ReviewDigest(data)}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if len(encoded) > artifactRequestLimit {
		return &artifactTooLargeError{name: name, rawBytes: len(data), requestBytes: len(encoded), limit: artifactRequestLimit}
	}
	// Pass the already encoded request through the client without encoding
	// the artifact's base64 data a second time.
	return s.runtime(id, "artifact", json.RawMessage(encoded), nil)
}
func (s *remoteReviewStore) Finalize(run board.ReviewRun, report []byte) (board.ReviewRun, error) {
	dir, err := s.Staging(run.RunID)
	if err != nil {
		return run, err
	}
	request := api.ReviewFinalize{Run: run, Report: report}
	pendingPath := filepath.Join(s.root, run.RunID, "pending-finalization.json")
	if report == nil && run.ExecutionStatus == "interrupted" {
		data, found, err := fs.ReadRegularFileIfExists(s.root, pendingPath)
		if err != nil {
			return run, err
		}
		if found {
			if err := json.Unmarshal(data, &request); err != nil {
				return run, err
			}
			if !reflect.DeepEqual(request.Run.ReviewInput, run.ReviewInput) {
				return run, archiveError("pending finalization identity conflict")
			}
			err = s.runtime(run.RunID, "finalize", request, &run)
			return run, err
		}
	}

	for _, name := range []string{"output.raw", "stdout.log", "error.log", board.ReviewProcessEvidence} {
		data, found, err := fs.ReadRegularFileIfExists(s.root, filepath.Join(dir, name))
		if err != nil {
			return run, err
		}
		if found {
			request.Files = append(request.Files, api.ReviewArtifact{Name: name, Data: data, Digest: board.ReviewDigest(data)})
		}
	}
	// Retain exact pending material before transport. It remains local evidence
	// on lease loss; a retry never silently reruns the reviewer process.
	data, err := json.Marshal(request)
	if err != nil {
		return run, err
	}
	if err := fs.WriteTextAtomic(s.root, pendingPath, string(data), true); err != nil {
		return run, err
	}
	err = s.runtime(run.RunID, "finalize", request, &run)
	return run, err
}
func (s *remoteReviewStore) Publish(id string) (board.ReviewRun, map[string]error, error) {
	run, err := s.Run(id)
	if err != nil {
		return run, nil, err
	}
	proof, err := s.session.ReviewAuthority(context.Background(), "review-publish:"+id, id, run.TaskIDs)
	if err != nil {
		return run, nil, awaitingRun(id, err)
	}
	if proof == nil {
		proof = &client.Claim{}
	}
	proof.ReviewWriter = s.writers[id]
	raw, err := s.session.Project.ReviewRuntime(context.Background(), client.NewKey(), id, "publish", map[string]string{}, proof)
	if err == nil {
		err = json.Unmarshal(raw, &run)
	}
	return run, nil, err
}
func (s *remoteReviewStore) evidence(id, kind, name string) ([]byte, error) {
	raw, err := s.session.Project.ReviewEvidence(context.Background(), id, kind, name)
	var data []byte
	if err == nil {
		err = json.Unmarshal(raw, &data)
	}
	return data, err
}
func (s *remoteReviewStore) Original(id, name string) ([]byte, error) {
	return s.evidence(id, "original", name)
}
func (s *remoteReviewStore) Input(id, name string) ([]byte, error) {
	return s.evidence(id, "input", name)
}
func (s *remoteReviewStore) Incremental(id string) ([]byte, error) {
	return s.evidence(id, "incremental", "")
}
func (s *remoteReviewStore) Remaining(ids []string) ([]string, error) {
	return s.session.Project.ReviewRemaining(context.Background(), ids)
}
func (s *remoteReviewStore) Complete(id string) error                    { _, err := s.status(id); return err }
func (s *remoteReviewStore) NeedsInterpretation(id string) (bool, error) { return s.status(id) }
func (s *remoteReviewStore) status(id string) (bool, error) {
	raw, err := s.session.Project.ReviewEvidence(context.Background(), id, "status", "")
	var value struct {
		NeedsInterpretation bool `json:"needs_interpretation"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &value)
	}
	return value.NeedsInterpretation, err
}

// Compacted reads the optional compacted field of the run resource; a server
// that predates compaction omits it, and its runs are never compacted. A
// receipt the server cannot validate is an error, never "not compacted".
func (s *remoteReviewStore) Compacted(id string) (bool, error) {
	raw, err := s.session.Project.ReviewResource(context.Background(), "runs", id)
	var value api.ReviewRunState
	if err == nil {
		err = json.Unmarshal(raw, &value)
	}
	if err == nil && value.CompactionError != "" {
		err = errors.New(value.CompactionError)
	}
	return value.Compacted, err
}

var _ reviewStore = (*remoteReviewStore)(nil)
