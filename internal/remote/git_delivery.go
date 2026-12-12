package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/statemachine/clientdelivery"
)

// GitCommandTimeout bounds one Git process of this package. Tests replace it;
// nothing else writes it.
var GitCommandTimeout = 60 * time.Second

// gitCommand uses direct argv, bounded streams and an owned process tree. Git
// diagnostics can contain authenticated URLs, so the error keeps only a
// sanitized, bounded diagnostic for the local user; text that leaves this
// machine goes through ServerText, which drops it.
func gitCommand(ctx context.Context, dir string, args ...string) (string, error) {
	return gitCommandEnv(ctx, dir, nil, args...)
}

// gitCommandEnv is gitCommand with extra environment entries.
func gitCommandEnv(ctx context.Context, dir string, extra []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, GitCommandTimeout)
	defer cancel()
	env := append(append(process.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"), extra...)
	result, err := probe.CaptureWithEnvDirLimit(ctx, "git", gitArgs(runtime.GOOS, args), env, dir, 1<<20)
	if err != nil {
		return "", newGitTransportError(err)
	}
	if result.Code != 0 || result.Overflow {
		return "", newGitError(result.Stderr)
	}
	return strings.TrimSpace(result.Stdout), nil
}

// gitArgs adds core.longpaths on Windows. Without it Git for Windows cannot
// check out a file whose path exceeds MAX_PATH, and a worktree below a long user
// name and task ID holds such files. The option does not relax the length check
// of GIT_DIR that "git worktree add" makes ("'$GIT_DIR' too big"); that one
// needs a short worktree path. Other platforms keep their arguments.
func gitArgs(goos string, args []string) []string {
	if goos != "windows" {
		return args
	}
	return append([]string{"-c", "core.longpaths=true"}, args...)
}

// PublishCommit publishes only an immutable generation-specific delivery ref. A
// retry first inspects that ref, including after a push returned an error.
// It neither rewrites branches nor interprets transport failure as failure to push.
func (s *Session) PublishCommit(ctx context.Context, dir, task, commit string, credential Credential) (api.DeliveryEvidence, error) {
	return s.publishCommit(ctx, dir, task, commit, "delivery", credential)
}

// PublishBaseline retains a start commit in the bound repository. It carries no
// completion authority; a later review move needs a separate delivery attestation.
func (s *Session) PublishBaseline(ctx context.Context, dir, task, commit string, credential Credential) (api.DeliveryEvidence, error) {
	return s.publishCommit(ctx, dir, task, commit, "baseline", credential)
}
func (s *Session) publishCommit(ctx context.Context, dir, task, commit, purpose string, credential Credential) (api.DeliveryEvidence, error) {
	var value api.DeliveryEvidence
	validCredential := !credential.Lost && credential.ResourceKind == "" && credential.TaskID == task && credential.ProjectID == s.Info.ID && credential.ClientID == s.Client.ClientID()
	if !validCredential {
		return value, &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.git_credential_required")}
	}
	if err := s.transport().Verify(ctx, dir); err != nil {
		return value, err
	}
	if commit == "" {
		var err error
		commit, err = gitCommand(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil {
			return value, err
		}
	}
	if !api.CommitSHA(commit) {
		return value, errors.New(config.Text("remote.git_full_sha"))
	}
	if _, err := gitCommand(ctx, dir, "cat-file", "-e", commit+"^{commit}"); err != nil {
		return value, err
	}
	taskView, err := s.Project.Show(ctx, task)
	if err != nil {
		return value, err
	}
	params := clientdelivery.Params{}
	state, ok := clientdelivery.Step(clientdelivery.Initial(params), clientdelivery.Authorize{
		Credential: validCredential, Commit: api.CommitSHA(commit),
		Claim: taskView.Claim != nil && taskView.Claim.Generation == credential.Generation && taskView.Claim.ExecutionID == credential.ExecutionID && api.ClaimStands(taskView.Claim.Status),
	}, params)
	if !ok {
		return value, &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.git_owner_changed")}
	}
	ref := api.DeliveryRef(s.Info.ID, task, credential.Generation, commit)
	exists, err := observeTransportRef(ctx, s.transport(), dir, ref, commit)
	state, ok = clientdelivery.Step(state, clientdelivery.Observe{Known: err == nil, Exists: exists}, params)
	if !ok {
		if err != nil {
			return value, err
		}
		return value, errors.New(config.Text("remote.git_publication_unconfirmed"))
	}
	if state.Phase == clientdelivery.PhaseMissing {
		pushErr := s.transport().CreateRef(ctx, dir, ref, commit, false)
		exists, err = observeTransportRef(ctx, s.transport(), dir, ref, commit)
		state, ok = clientdelivery.Step(state, clientdelivery.AfterPush{Known: err == nil, Exists: exists}, params)
		if !ok {
			return value, errors.Join(pushErr, err, errors.New(config.Text("remote.git_publication_unconfirmed")))
		}
	}
	value = api.DeliveryEvidence{Purpose: purpose, TaskID: task, ExecutionID: credential.ExecutionID, Generation: credential.Generation, CardRevision: taskView.Revision, Commit: commit, Ref: ref, Remote: s.Info.Remote, ObservedAt: time.Now().UTC()}
	// A deterministic key binds the inspected content version; retries cannot
	// turn one upload into authority for an unrelated version.
	key := "delivery-" + digestDelivery(value)
	previous, err := s.Project.Delivery(ctx, task, commit)
	state, ok = clientdelivery.Step(state, clientdelivery.Receipt{
		SameSubject: err == nil && previous.TaskID == task && previous.Commit == commit && previous.Purpose == value.Purpose && previous.ExecutionID == value.ExecutionID && previous.Remote == value.Remote && previous.Ref == value.Ref,
		SameVersion: previous.Generation == value.Generation && previous.CardRevision == value.CardRevision,
	}, params)
	if !ok {
		return value, errors.New(config.Text("remote.git_delivery_mismatch"))
	}
	if state.Phase == clientdelivery.PhaseReusing {
		value = previous
	}
	if _, ok := clientdelivery.Step(state, clientdelivery.Publish{KeyBound: key == "delivery-"+digestDelivery(value)}, params); !ok {
		return value, errors.New(config.Text("remote.git_delivery_mismatch"))
	}
	return s.Project.PublishDelivery(ctx, key, value, *credential.Claim())
}

// FetchDelivery verifies the registered repository's evidence reference before
// loading the object; a cached object alone never satisfies a published delivery.
func (s *Session) FetchDelivery(ctx context.Context, dir, task, commit string) (api.DeliveryEvidence, error) {
	value, err := s.Project.Delivery(ctx, task, commit)
	if err != nil {
		return value, err
	}
	sameSubject := value.TaskID == task && value.Commit == commit && value.Remote == s.Info.Remote && value.Ref == api.DeliveryRef(s.Info.ID, task, value.Generation, commit) && api.CommitSHA(commit)
	if !sameSubject {
		return value, errors.New(config.Text("remote.git_delivery_mismatch"))
	}
	if err := s.transport().Verify(ctx, dir); err != nil {
		return value, err
	}
	exists, err := observeTransportRef(ctx, s.transport(), dir, value.Ref, commit)
	params := clientdelivery.Params{}
	if _, ok := clientdelivery.Step(clientdelivery.Initial(params), clientdelivery.Fetch{SameSubject: sameSubject, Bound: true, Observed: err == nil && exists}, params); !ok {
		return value, errors.Join(err, s.transportFailure("git_commit_unavailable"))
	}
	if err := s.transport().FetchObject(ctx, dir, value.Ref); err != nil {
		return value, err
	}
	_, err = gitCommand(ctx, dir, "cat-file", "-e", commit+"^{commit}")
	return value, err
}

// FetchCommit checks a review/dependency commit through the bound transport.
// Origin verification still contacts the common remote for cached objects.
func (s *Session) FetchCommit(ctx context.Context, dir, commit string) error {
	if !api.CommitSHA(commit) {
		return errors.New(config.Text("remote.git_evidence_sha"))
	}
	if err := s.transport().Verify(ctx, dir); err != nil {
		return err
	}
	if err := s.transport().FetchObject(ctx, dir, commit); err != nil {
		return err
	}
	_, err := gitCommand(ctx, dir, "cat-file", "-e", commit+"^{commit}")
	return err
}

func digestDelivery(value api.DeliveryEvidence) string {
	value.ObservedAt = time.Time{}
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// LocalCommit resolves a local baseline without trusting a ref as an option.
func LocalCommit(ctx context.Context, dir string) (string, error) {
	return gitCommand(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
}
