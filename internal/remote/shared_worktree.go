package remote

import (
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/handoffproof"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/statemachine/clientworktree"
)

type SharedHost struct {
	*Session
	key ed25519.PrivateKey
}

func NewSharedHost(session *Session, key ed25519.PrivateKey) *SharedHost {
	return &SharedHost{Session: session, key: slices.Clone(key)}
}

func (s *SharedHost) subject(run sharedRun) handoffproof.Subject {
	return handoffproof.Subject{Project: s.Info.ID, Host: s.Client.ClientID(), Task: run.TaskID, Execution: run.ExecutionID, Generation: run.Generation}
}

type SharedExecution struct {
	TaskID      string `json:"task_id"`
	ExecutionID string `json:"execution_id"`
	Generation  uint64 `json:"generation"`
	WorktreeID  string `json:"worktree_id"`
	Path        string `json:"path"`
	Branch      string `json:"branch"`
	Base        string `json:"base"`
}

type sharedRun struct {
	DrainProof string `json:"-"`
	SharedExecution
	MainIdentity fs.Identity               `json:"main_identity"`
	PathIdentity fs.Identity               `json:"path_identity"`
	Head         string                    `json:"head"`
	Main         string                    `json:"main"`
	ClaimKey     string                    `json:"claim_key"`
	Request      api.ClaimRequest          `json:"request"`
	Tip          string                    `json:"tip,omitempty"`
	Phase        string                    `json:"phase"`
	Attempt      string                    `json:"attempt,omitempty"`
	Submit       *api.HandoffCommitRequest `json:"submit,omitempty"`
	SubmitKey    string                    `json:"submit_key,omitempty"`
}

func sharedConflict() error {
	return &api.Error{Code: api.CodeHandoffConflict, Message: config.Text("remote.shared_conflict")}
}
func writerUnconfirmed() error {
	return &api.Error{Code: api.CodeStopWriteRequired, Message: config.Text("remote.shared_stop_required")}
}

func (s *SharedHost) withSharedLock(ctx context.Context, task string, fn func(api.TaskHandoffView, string) error) (err error) {
	if len(s.key) != ed25519.PrivateKeySize || runtime.GOOS != "linux" || s.Info.Remote == "" || !api.ValidIdentity(task) {
		return sharedConflict()
	}
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE"} {
		if process.Getenv(key) != "" {
			return sharedConflict()
		}
	}
	view, err := s.Project.TaskHandoff(ctx, task)
	if err != nil {
		return err
	}
	if !api.ValidIdentity(view.HeadTaskID) || view.Role == board.HandoffRoleStandalone || !slices.Contains(view.Members, task) {
		return sharedConflict()
	}
	root, err := s.LocalDataRoot()
	if err != nil {
		return err
	}
	dir := filepath.Join(root, "shared-worktrees", view.HeadTaskID)
	if err := fs.EnsurePrivateDirectory(s.Home, dir, true); err != nil {
		return err
	}
	file, err := fs.OpenLockFile(s.Home, filepath.Join(dir, "writer.lock"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	lock, ok, err := fs.TryLockExclusive(file)
	if err != nil {
		return err
	}
	if !ok {
		return writerUnconfirmed()
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	current, err := s.Project.TaskHandoff(ctx, task)
	if err != nil {
		return err
	}
	if current.HeadTaskID != view.HeadTaskID || current.TaskID != task || !slices.Equal(current.Members, view.Members) {
		return sharedConflict()
	}
	return fn(current, dir)
}

func (s *SharedHost) storeShared(dir string, run sharedRun) error {
	path := filepath.Join(dir, run.TaskID+".json")
	if err := writePrivateJSON(s.Home, path, run); err != nil {
		return err
	}
	return fs.SyncFile(s.Home, path)
}

func (s *SharedHost) loadShared(dir, task string) (sharedRun, bool, error) {
	if !api.ValidIdentity(task) {
		return sharedRun{}, false, sharedConflict()
	}
	v, ok, err := readJSONIfExists[sharedRun](s.Home, filepath.Join(dir, task+".json"))
	if err != nil || !ok {
		return v, ok, err
	}
	if v.TaskID != task || v.Head != filepath.Base(dir) || v.Request.ClientID != s.Client.ClientID() || v.Request.SharedWorktreeID != v.WorktreeID ||
		!api.ValidIdentity(v.WorktreeID) || !api.ValidIdentity(v.ExecutionID) || v.Request.ExecutionID != v.ExecutionID || v.Request.Start == nil || v.ClaimKey == "" || !api.CommitSHA(v.Base) || !filepath.IsAbs(v.Main) {
		return v, false, sharedConflict()
	}
	if v.Phase == "writing" || v.Phase == "drained" {
		if err := s.acceptWriterReceipt(dir, &v); err != nil {
			return v, false, err
		}
	}
	return v, true, nil
}

func (s *SharedHost) verifySharedPath(ctx context.Context, run sharedRun, freeze *board.HandoffChainFreeze, tip string) error {
	return s.verifySharedCheckout(ctx, run, freeze, tip, false)
}

func (s *SharedHost) verifySharedCheckout(ctx context.Context, run sharedRun, freeze *board.HandoffChainFreeze, tip string, resume bool) error {
	if freeze == nil || freeze.WorktreeGeneration == 0 || freeze.WorktreeID != run.WorktreeID || freeze.HeadTaskID != run.Head || freeze.Binding.ProjectID != s.Info.ID || freeze.Binding.Remote != s.Info.Remote ||
		run.Path != projectWorktreePath(run.Main, run.Head, freeze.WorktreeGeneration) || run.Branch != api.ExecutionBranch(s.Info.ID, run.Head, freeze.WorktreeGeneration) || !api.CommitSHA(tip) {
		return sharedConflict()
	}
	if id, err := fs.DirectoryIdentity(volumeRoot(run.Main), run.Main); err != nil || id != run.MainIdentity {
		return errors.Join(err, sharedConflict())
	}
	if id, err := fs.DirectoryIdentity(volumeRoot(run.Path), run.Path); err != nil || id != run.PathIdentity {
		return errors.Join(err, sharedConflict())
	}
	if ok, err := fs.RegularFileExists(run.Path, filepath.Join(run.Path, ".git")); err != nil || !ok {
		return errors.Join(err, sharedConflict())
	}
	if err := s.transport().Verify(ctx, run.Path); err != nil {
		return err
	}
	main, err := MainWorktree(ctx, run.Path)
	if err != nil || main != run.Main {
		return errors.Join(err, sharedConflict())
	}
	tree := ExecutionWorktree{Path: run.Path, Branch: run.Branch, Base: run.Base}
	ready, conflict, err := inspectExecutionWorktree(ctx, main, tree)
	if err != nil || conflict || !ready {
		return errors.Join(err, sharedConflict())
	}
	listing, err := gitCommand(ctx, main, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	var dir string
	matches := 0
	for field := range strings.SplitSeq(listing, "\x00") {
		if path, ok := strings.CutPrefix(field, "worktree "); ok {
			dir = filepath.Clean(path)
		}
		if dir == run.Path && (field == "locked" || strings.HasPrefix(field, "locked ") || field == "prunable" || strings.HasPrefix(field, "prunable ")) {
			return sharedConflict()
		}
		if field == "branch refs/heads/"+run.Branch {
			if dir != run.Path {
				return sharedConflict()
			}
			matches++
		}
	}
	if matches != 1 {
		return sharedConflict()
	}
	gitDir, err := gitCommand(ctx, run.Path, "rev-parse", "--absolute-git-dir")
	if err != nil || !filepath.IsAbs(gitDir) {
		return errors.Join(err, sharedConflict())
	}
	if ok, err := fs.DirectoryExists(volumeRoot(gitDir), gitDir); err != nil || !ok {
		return errors.Join(err, sharedConflict())
	}
	back, err := fs.ReadRegularFile(gitDir, filepath.Join(gitDir, "gitdir"))
	if err != nil || strings.TrimSuffix(string(back), "\n") != filepath.Join(run.Path, ".git") {
		return errors.Join(err, sharedConflict())
	}
	branchLock, err := gitCommand(ctx, run.Path, "rev-parse", "--path-format=absolute", "--git-path", "refs/heads/"+run.Branch+".lock")
	if err != nil || !filepath.IsAbs(branchLock) {
		return errors.Join(err, sharedConflict())
	}
	if _, err := os.Lstat(branchLock); !errors.Is(err, os.ErrNotExist) {
		return errors.Join(err, sharedConflict())
	}
	for _, name := range []string{"MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "sequencer", "BISECT_LOG", "BISECT_START", "REBASE_HEAD", "index.lock", "HEAD.lock"} {
		if _, err := os.Lstat(filepath.Join(gitDir, name)); !errors.Is(err, os.ErrNotExist) {
			return errors.Join(err, sharedConflict())
		}
	}
	statusArgs := []string{"--no-optional-locks", "-c", "core.fsmonitor=false", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none"}
	if resume {
		statusArgs = []string{"ls-files", "--unmerged", "-z"}
	}
	status, err := gitCommand(ctx, run.Path, statusArgs...)
	if err != nil || status != "" {
		return errors.Join(err, sharedConflict())
	}
	flags, err := gitCommand(ctx, run.Path, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	for item := range strings.SplitSeq(flags, "\x00") {
		if len(item) > 0 && (item[0] == 'S' || item[0] >= 'a' && item[0] <= 'z') {
			return sharedConflict()
		}
	}
	head, err := LocalCommit(ctx, run.Path)
	if err != nil || head != tip {
		return errors.Join(err, sharedConflict())
	}
	return nil
}

func (s *SharedHost) verifySharedOwner(ctx context.Context, run sharedRun, view api.TaskHandoffView) (Credential, error) {
	f := view.Freeze
	if f == nil || f.WorktreeClientID != s.Client.ClientID() || view.TaskID != run.TaskID || view.State != "working" || view.Record != nil || f.WorktreeID != run.WorktreeID {
		return Credential{}, sharedConflict()
	}
	c, ok, err := s.credentialFor(run.TaskID, run.ExecutionID)
	if err != nil || !ok || c.Lost || c.Generation != run.Generation || c.SharedWorktreeID != run.WorktreeID || c.Worktree != run.Path || c.Branch != run.Branch || c.BaseCommit != run.Base {
		return Credential{}, errors.Join(err, sharedConflict())
	}
	if err := s.renewShared(ctx, c); err != nil {
		return Credential{}, err
	}
	return c, nil
}

func (s *SharedHost) renewShared(ctx context.Context, c Credential) error {
	if err := s.checkExecution(ctx, c); err != nil {
		return err
	}
	renewed, err := s.Project.Renew(ctx, c.TaskID, *c.Claim())
	if err != nil {
		return err
	}
	if renewed.Claim.Status != api.ClaimActive || renewed.Claim.ExecutionID != c.ExecutionID || renewed.Claim.Generation != c.Generation || renewed.Claim.ClientID != c.ClientID {
		return sharedConflict()
	}
	return nil
}

func sharedStep(phase clientworktree.Phase, event clientworktree.Event) error {
	if _, ok := clientworktree.Step(clientworktree.State{Phase: phase}, event, clientworktree.Params{}); !ok {
		return sharedConflict()
	}
	return nil
}

func (s *SharedHost) rebuildSharedPath(ctx context.Context, run sharedRun) error {
	if err := prepareProjectWorktreeDir(ctx, run.Main, run.Path); err != nil {
		return err
	}
	tree := ExecutionWorktree{Path: run.Path, Branch: run.Branch, Base: run.Base}
	ready, conflict, err := inspectExecutionWorktree(ctx, run.Main, tree)
	if err != nil || conflict {
		return errors.Join(err, sharedConflict())
	}
	if !ready {
		if _, err := gitCommand(ctx, run.Main, "worktree", "add", "-b", run.Branch, run.Path, run.Base); err != nil {
			return err
		}
	}
	return nil
}

func (s *SharedHost) sharedOrigin(ctx context.Context, dir string, view api.TaskHandoffView, main string) (sharedRun, error) {
	rec, f := view.IncomingRecord, view.Freeze
	if rec == nil || f == nil || rec.FromTaskID != view.IncomingTaskID || rec.ToTaskID != view.TaskID || rec.HostClientID != s.Client.ClientID() || rec.WorktreeID != f.WorktreeID || rec.HeadBaseCommit != f.HeadBaseCommit || !rec.Stage.Valid() {
		return sharedRun{}, sharedConflict()
	}
	prev, ok, err := s.loadShared(dir, rec.FromTaskID)
	if err != nil || !ok || prev.Phase != "drained" || prev.Submit == nil || prev.SubmitKey == "" || prev.Attempt == "" {
		return prev, errors.Join(err, writerUnconfirmed())
	}
	if prev.Main != main || prev.Generation != rec.FromGeneration || prev.ExecutionID != rec.FromExecutionID || prev.Tip != rec.HandoffCommit || prev.Submit.HandoffCommit != rec.HandoffCommit || prev.Submit.Stage != rec.Stage || prev.Submit.ToTaskID != rec.ToTaskID {
		return prev, sharedConflict()
	}
	proof, err := s.sharedProof(prev)
	if err != nil || proof.HandoffCommit != prev.Tip || !s.matchingStage(*rec, prev) {
		return prev, errors.Join(err, writerUnconfirmed())
	}
	if err := s.verifySharedPath(ctx, prev, f, prev.Tip); err != nil {
		return prev, err
	}
	if err := s.verifyStageRef(ctx, main, rec); err != nil {
		return prev, err
	}
	return prev, nil
}

func (s *SharedHost) verifyStageRef(ctx context.Context, main string, rec *board.HandoffRecord) error {
	evidence, err := s.FetchDelivery(ctx, main, rec.FromTaskID, rec.HandoffCommit)
	if err != nil {
		return err
	}
	if evidence.Purpose != board.HandoffPurpose(rec.HeadBaseCommit, rec.HandoffCommit) || evidence.ExecutionID != rec.FromExecutionID || evidence.Generation != rec.FromGeneration {
		return sharedConflict()
	}
	return nil
}
