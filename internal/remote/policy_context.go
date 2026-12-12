package remote

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

// sessionPolicyMu guards Info.Policy and the policy values of the
// configuration of every session once Open returned: RefreshPolicy may run in
// the background of a long-running process while other work reads them. One
// lock for all sessions keeps Session copyable; a process holds few of them.
var sessionPolicyMu sync.Mutex

// PolicyRevision is the project policy revision this session works with: the
// revision of the policy the server answered at registration or at the last
// refresh, 0 when the project has none or the server keeps no policies.
func (s *Session) PolicyRevision() uint64 {
	return s.CurrentPolicy().Revision
}

// CurrentPolicy is the project policy this session works with, revision 0
// when the project has none. A long-running process refreshes the policy in
// the background while other work of the same session reads it, so the
// policy fields are read and replaced under a lock.
func (s *Session) CurrentPolicy() api.ProjectPolicy {
	sessionPolicyMu.Lock()
	defer sessionPolicyMu.Unlock()
	if s.Info.Policy == nil {
		return api.ProjectPolicy{}
	}
	return *s.Info.Policy
}

// PolicyAnnounced reports whether a policy version a server announced (an
// event page, a change event, a lease renewal) is newer than the policy this
// session works with, so the policy should be read again. Revision 0 announces
// nothing: an older server sends no version.
func (s *Session) PolicyAnnounced(epoch string, revision uint64) bool {
	if revision == 0 {
		return false
	}
	return config.KnownPolicy(PolicySnapshot(s.CurrentPolicy())).Behind(epoch, revision)
}

// BranchMode is the git.branch_mode in effect for this session: the policy
// value when a policy applies, otherwise the local one. A session built
// without a configuration has no local value and reports the default, as a
// configuration without the key does.
func (s *Session) BranchMode() string {
	sessionPolicyMu.Lock()
	defer sessionPolicyMu.Unlock()
	return s.branchModeLocked()
}

func (s *Session) branchModeLocked() string {
	if s.config == nil {
		return config.DefaultGit().BranchMode
	}
	return s.config.Git.BranchMode
}

// requestPolicy reads both request fields from the same adopted version.
func (s *Session) requestPolicy() (uint64, string) {
	sessionPolicyMu.Lock()
	defer sessionPolicyMu.Unlock()
	var revision uint64
	if s.Info.Policy != nil {
		revision = s.Info.Policy.Revision
	}
	return revision, s.branchModeLocked()
}

// RefreshPolicy reads the project policy again with the policy refresh
// function, which writes the cache when the answer is newer, and applies it
// to the session and its configuration.
func (s *Session) RefreshPolicy(ctx context.Context) error {
	policy, cacheErr, err := s.FetchPolicy(ctx)
	if err != nil {
		return err
	}
	if cacheErr != nil {
		remark("project_policy_cache_failed", config.Text("policy.cache_write_failed", cacheErr.Error()))
	}
	s.AdoptPolicy(policy)
	return nil
}

// AdoptPolicy makes policy, an answer of the server, the policy of the session
// and applies it to its configuration. A long-running process that reads the
// policy itself, and reports a failed cache write its own way, adopts the
// answer here.
func (s *Session) AdoptPolicy(policy api.ProjectPolicy) {
	sessionPolicyMu.Lock()
	defer sessionPolicyMu.Unlock()
	snapshot := PolicySnapshot(policy)
	if current := s.Info.Policy; current != nil && !config.KnownPolicy(PolicySnapshot(*current)).Accepts(snapshot) {
		return
	}
	s.Info.Policy = &policy
	if s.config != nil {
		config.ApplyServerPolicy(s.config, snapshot)
	}
}

// WithCurrentPolicy sends a request that carries the policy revision and
// branch mode of the session. When the server refuses it as stale, the policy
// is read again and the request is sent once more with the new values,
// through the same idempotency key: a stale refusal writes no receipt. A
// second stale refusal is an error that names the server's revision.
// refreshed runs between the two attempts, after the refresh, so a caller
// can adapt what depends on the policy (a start branch, a journal).
func (s *Session) WithCurrentPolicy(ctx context.Context, send func(revision uint64, branchMode string) error, refreshed func() error) error {
	err := send(s.requestPolicy())
	if !api.IsCode(err, api.CodePolicyRevisionStale) {
		return err
	}
	if err := s.RefreshPolicy(ctx); err != nil {
		return err
	}
	if refreshed != nil {
		if err := refreshed(); err != nil {
			return err
		}
	}
	return s.StillStale(ctx, send(s.requestPolicy()))
}

// StillStale turns a second stale refusal, the one after a refresh, into an
// error that names the server's current revision and the revision this client
// read, followed by the server's own refusal text, which names the revision
// the request actually carried. When both revisions are the same the policy
// did not change again: the request did not carry the revision the client
// read, and running the command again would fail the same way, so the message
// says so instead of pointing at kander policy show, and is returned as a
// staleNotCarried so the command output does not put the "policy changed"
// prefix of the code in front of it. Any other result passes through.
func (s *Session) StillStale(ctx context.Context, err error) error {
	if !api.IsCode(err, api.CodePolicyRevisionStale) {
		return err
	}
	answer := err.Error()
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		answer = apiErr.Message
	}
	client := strconv.FormatUint(s.PolicyRevision(), 10)
	current := "?"
	if policy, readErr := s.Project.Policy(ctx); readErr == nil {
		current = strconv.FormatUint(policy.Revision, 10)
	}
	if current == client {
		return &staleNotCarried{err: &api.Error{Code: api.CodePolicyRevisionStale, Message: config.Text("remote.policy_stale_not_carried", current, client, answer)}}
	}
	return &api.Error{Code: api.CodePolicyRevisionStale, Message: config.Text("remote.policy_still_stale", current, client, answer)}
}

// staleNotCarried marks a second stale refusal while the client read the
// server's current revision. Its text and its *api.Error are the ones of any
// other stale refusal; classify only leaves out the generic prefix, which says
// that the policy changed and so contradicts the message.
type staleNotCarried struct{ err *api.Error }

func (s *staleNotCarried) Error() string { return s.err.Error() }

func (s *staleNotCarried) Unwrap() error { return s.err }
