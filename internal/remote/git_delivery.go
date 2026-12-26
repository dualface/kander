package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/statemachine/clientcontinuation"
	"github.com/dualface/kander/v2/internal/statemachine/clientdelivery"
)

var GitCommandTimeout = 60 * time.Second

func gitCommand(ctx context.Context, dir string, args ...string) (string, error) {
	return gitCommandEnv(ctx, dir, nil, args...)
}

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

func gitArgs(goos string, args []string) []string {
	if goos != "windows" {
		return args
	}
	return append([]string{"-c", "core.longpaths=true"}, args...)
}

func (s *Session) PublishCommit(ctx context.Context, dir, task, commit string, credential Credential) (api.DeliveryEvidence, error) {
	return s.publishCommit(ctx, dir, task, commit, "delivery", credential)
}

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
	value = api.DeliveryEvidence{Purpose: purpose, TaskID: task, ExecutionID: credential.ExecutionID, Generation: credential.Generation, CardRevision: taskView.Revision, Commit: commit, Ref: ref, Remote: s.Info.Remote, ObservedAt: time.Now().UTC()}
	if taskView.HandoffBase != "" && purpose != "baseline" {
		if err := s.tail.signPublication(ctx, dir, &value); err != nil {
			return value, err
		}
	}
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
	key := "delivery-" + digestDelivery(value)
	previous, err := s.Project.Delivery(ctx, task, commit)
	state, ok = clientdelivery.Step(state, clientdelivery.Receipt{
		SameSubject: err == nil && previous.TaskID == task && previous.Commit == commit && previous.Purpose == value.Purpose && previous.ExecutionID == value.ExecutionID && previous.Remote == value.Remote && previous.Ref == value.Ref && previous.HandoffProof == value.HandoffProof,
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

func LocalCommit(ctx context.Context, dir string) (string, error) {
	return gitCommand(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
}

const (
	gitDiagnosticLimit = 300

	gitDiagnosticInput = 64 << 10
	gitRedacted        = "[REDACTED]"
)

var (
	gitANSIPattern = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)")

	gitHeaderPattern   = regexp.MustCompile(`(?i)authorization|extraheader`)
	gitUserinfoPattern = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^\s/]+@`)
	gitQueryPattern    = regexp.MustCompile(`(?i)([?&;][A-Za-z0-9_.-]*(?:token|secret|password|passwd|key|sig|auth)[A-Za-z0-9_.-]*=)[^\s&#'"]*`)

	gitTokenPatterns = []*regexp.Regexp{
		regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{16,}`),
		regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
		regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`),
		regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{12,}`),
	}
	gitAssignPattern = regexp.MustCompile(`(?i)((?:token|password|passwd|secret)\s*[:=]\s*)[^\s'"&]+`)
)

type gitError struct {
	plain      string
	diagnostic string

	cause error
}

func newGitError(stderr string) *gitError {
	return &gitError{plain: config.Text("remote.git_unverified"), diagnostic: gitDiagnostic(stderr)}
}

func newGitTransportError(cause error) *gitError {
	return &gitError{plain: config.Text("remote.git_interrupted"), diagnostic: gitDiagnostic(probe.FailureDetail(cause)), cause: cause}
}

func (e *gitError) Error() string {
	switch {
	case e.diagnostic == "":
		return e.plain
	case e.cause != nil:
		return config.Text("remote.git_cause", e.plain, e.diagnostic)
	}
	return config.Text("remote.git_diagnostic", e.plain, e.diagnostic)
}

func (e *gitError) Unwrap() error { return e.cause }

func GitDiagnostic(stderr string) string {
	return gitDiagnostic(stderr)
}

func gitDiagnostic(stderr string) string {
	if len(stderr) > gitDiagnosticInput {
		stderr = stderr[len(stderr)-gitDiagnosticInput:]
	}
	text := gitANSIPattern.ReplaceAllString(strings.ToValidUTF8(stderr, ""), "")
	lines := strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' })
	words := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Map(func(r rune) rune {
			switch {
			case r == '\t':
				return ' '
			case unicode.IsPrint(r):
				return r
			}
			return -1
		}, line)

		line = gitUserinfoPattern.ReplaceAllString(line, "${1}"+gitRedacted+"@")

		if loc := gitHeaderPattern.FindStringIndex(line); loc != nil {
			line = line[:loc[1]] + " " + gitRedacted
		}
		words = append(words, strings.Fields(line)...)
	}
	result := redactGitSecrets(strings.Join(words, " "))
	if runes := []rune(result); len(runes) > gitDiagnosticLimit {
		result = "..." + string(runes[len(runes)-gitDiagnosticLimit+3:])
	}
	return result
}

func redactGitSecrets(text string) string {
	text = gitUserinfoPattern.ReplaceAllString(text, "${1}"+gitRedacted+"@")
	text = gitQueryPattern.ReplaceAllString(text, "${1}"+gitRedacted)
	for _, pattern := range gitTokenPatterns {
		text = pattern.ReplaceAllString(text, gitRedacted)
	}
	return gitAssignPattern.ReplaceAllString(text, "${1}"+gitRedacted)
}

func ServerText(err error) string {
	if err == nil {
		return ""
	}
	var found []*gitError
	collectGitErrors(err, &found)
	text := err.Error()
	if len(found) == 0 {
		return text
	}

	ordered := append([]*gitError(nil), found...)
	sort.SliceStable(ordered, func(i, j int) bool { return len(ordered[i].Error()) > len(ordered[j].Error()) })
	for _, git := range ordered {
		if !strings.Contains(text, git.Error()) {
			plain := make([]string, len(found))
			for i, entry := range found {
				plain[i] = entry.plain
			}
			return strings.Join(plain, "\n")
		}
		text = strings.ReplaceAll(text, git.Error(), git.plain)
	}
	return text
}

func collectGitErrors(err error, found *[]*gitError) {
	if git, ok := err.(*gitError); ok {
		*found = append(*found, git)
		return
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() error }:
		if inner := wrapped.Unwrap(); inner != nil {
			collectGitErrors(inner, found)
		}
	case interface{ Unwrap() []error }:
		for _, inner := range wrapped.Unwrap() {
			if inner != nil {
				collectGitErrors(inner, found)
			}
		}
	}
}

const continuationLimit = 32 << 20

type continuationFile struct {
	Path       string `json:"path"`
	Data       []byte `json:"data"`
	Executable bool   `json:"executable,omitzero"`
}

type Continuation struct {
	Base     string             `json:"base"`
	Index    string             `json:"index"`
	Worktree string             `json:"worktree"`
	Files    []continuationFile `json:"files,omitempty"`
}

func continuationFailure() error {
	return errors.New(config.Text("remote.continuation_recovery_required"))
}

func continuationGit(ctx context.Context, dir string, args ...string) (string, error) {
	result, err := probe.CaptureWithEnvDirLimit(ctx, "git", args, append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"), dir, continuationLimit)
	if err != nil || result.Code != 0 || result.Overflow {
		return "", continuationFailure()
	}
	return result.Stdout, nil
}

func captureContinuation(ctx context.Context, dir string) (value Continuation, err error) {
	value.Base, err = LocalCommit(ctx, dir)
	if err != nil {
		return value, err
	}
	value.Index, err = continuationGit(ctx, dir, "diff", "--binary", "--no-ext-diff", "--no-textconv", "--cached", "HEAD", "--")
	if err != nil {
		return value, err
	}
	value.Worktree, err = continuationGit(ctx, dir, "diff", "--binary", "--no-ext-diff", "--no-textconv", "--")
	if err != nil {
		return value, err
	}
	paths, err := continuationGit(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return value, err
	}
	total := len(value.Index) + len(value.Worktree)
	if total > continuationLimit {
		return value, continuationFailure()
	}
	for path := range strings.SplitSeq(paths, "\x00") {
		if path == "" {
			continue
		}
		if !filepath.IsLocal(path) || strings.Contains(path, "\\") {
			return value, continuationFailure()
		}
		full := filepath.Join(dir, filepath.FromSlash(path))
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() || info.Size() > int64(continuationLimit-total) {
			return value, continuationFailure()
		}
		data, err := fs.ReadRegularFile(dir, full)
		if err != nil {
			return value, err
		}
		total += len(data)
		if total > continuationLimit {
			return value, continuationFailure()
		}
		value.Files = append(value.Files, continuationFile{Path: path, Data: data, Executable: info.Mode().Perm()&0o111 != 0})
	}
	return value, nil
}

func continuationDigest(value Continuation) string {
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func VerifyContinuation(ctx context.Context, source string, expected Continuation) error {
	actual, err := captureContinuation(ctx, source)
	if err != nil || continuationDigest(actual) != continuationDigest(expected) {
		return continuationFailure()
	}
	return nil
}

func (s *Session) CaptureContinuation(ctx context.Context, credential Credential, base string) (Continuation, error) {
	value, err := captureContinuation(ctx, credential.Worktree)
	if err != nil {
		return value, err
	}
	again, err := captureContinuation(ctx, credential.Worktree)
	params := clientcontinuation.Params{}
	if _, ok := clientcontinuation.Step(clientcontinuation.Initial(params), clientcontinuation.Capture{BaseMatches: value.Base == base, EqualSnapshots: err == nil && continuationDigest(value) == continuationDigest(again)}, params); !ok {
		return value, continuationFailure()
	}
	root, err := s.LocalDataRoot()
	if err != nil {
		return value, err
	}
	path := filepath.Join(root, "continuations", credential.TaskID, credential.ExecutionID, continuationDigest(value)+".json")
	if err := fs.EnsurePrivateDirectory(s.Home, filepath.Dir(path), true); err != nil {
		return value, err
	}
	return value, writeJSON(s.Home, path, value)
}

func (s *Session) RestoreContinuation(ctx context.Context, target ExecutionWorktree, value Continuation, credential Credential) error {
	if value.Base != target.Base {
		return continuationFailure()
	}
	if err := s.checkExecution(ctx, credential); err != nil {
		return err
	}
	root, err := s.LocalDataRoot()
	if err != nil {
		return err
	}
	dir := filepath.Join(root, "continuation-intents", credential.TaskID, credential.ExecutionID)
	if err := fs.EnsurePrivateDirectory(s.Home, dir, true); err != nil {
		return err
	}
	return withCredentialLock(s.Home, credential, "continuation-"+credential.ExecutionID, func() error {
		path := filepath.Join(dir, "intent.json")
		expected := continuationDigest(value)
		previous, found, err := fs.ReadRegularFileIfExists(s.Home, path)
		if err != nil {
			return err
		}
		params := clientcontinuation.Params{}
		state, ok := clientcontinuation.Step(clientcontinuation.Initial(params), clientcontinuation.Lock{
			Owner: true, BaseMatches: value.Base == target.Base, IntentMatches: !found || string(previous) == expected,
		}, params)
		if !ok {
			return continuationFailure()
		}
		actual, err := captureContinuation(ctx, target.Path)
		if err != nil {
			return err
		}
		if _, ok := clientcontinuation.Step(state, clientcontinuation.Recover{Exact: continuationDigest(actual) == expected}, params); ok {
			return nil
		}
		state, ok = clientcontinuation.Step(state, clientcontinuation.Record{
			NoIntent: !found, BaseMatches: actual.Base == target.Base, Clean: actual.Index == "" && actual.Worktree == "" && len(actual.Files) == 0,
		}, params)
		if !ok {
			return continuationFailure()
		}
		err = fs.WriteTextAtomic(s.Home, path, expected, false)
		state, ok = clientcontinuation.Step(state, clientcontinuation.Apply{IntentSaved: err == nil}, params)
		if !ok {
			return errors.Join(err, continuationFailure())
		}
		for _, patch := range []struct {
			Name, Text string
			Index      bool
		}{{"index.patch", value.Index, true}, {"worktree.patch", value.Worktree, false}} {
			if patch.Text == "" {
				continue
			}
			patchPath := filepath.Join(dir, patch.Name)
			if err := fs.WriteTextAtomic(s.Home, patchPath, patch.Text, false); err != nil {
				return err
			}
			args := []string{"apply", "--binary", "--whitespace=nowarn"}
			if patch.Index {
				args = append(args, "--index")
			}
			args = append(args, "--", patchPath)
			if _, err := continuationGit(ctx, target.Path, args...); err != nil {
				return err
			}
		}
		for _, file := range value.Files {
			if !filepath.IsLocal(file.Path) || strings.Contains(file.Path, "\\") {
				return continuationFailure()
			}
			full := filepath.Join(target.Path, filepath.FromSlash(file.Path))
			if err := fs.EnsurePrivateDirectory(target.Path, filepath.Dir(full), true); err != nil {
				return err
			}
			if err := fs.WriteTextAtomic(target.Path, full, string(file.Data), false); err != nil {
				return err
			}
			if file.Executable {
				if err := os.Chmod(full, 0o700); err != nil {
					return err
				}
			}
		}
		actual, err = captureContinuation(ctx, target.Path)
		exact := err == nil && continuationDigest(actual) == expected
		var ownerErr error
		if exact {
			ownerErr = s.checkExecution(ctx, credential)
		}
		if _, ok := clientcontinuation.Step(state, clientcontinuation.Finish{Exact: exact, Owner: ownerErr == nil}, params); !ok {
			if ownerErr != nil {
				return ownerErr
			}
			return continuationFailure()
		}
		return nil
	})
}
