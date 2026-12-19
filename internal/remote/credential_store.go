package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientcredential"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcadmission"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
)

var ErrCredentialReleased = errors.New("execution credential was released")

type credentialHead struct {
	ExecutionID string `json:"execution_id"`
	Generation  uint64 `json:"generation"`
}

func readCredentialHead(home, dir string) (head credentialHead, found bool, err error) {
	head, found, err = readJSONIfExists[credentialHead](home, filepath.Join(dir, "latest-generation"))
	if err != nil {
		if isJSONDecodeError(err) {
			return head, true, errors.New(config.Text("remote.credential_head_damaged"))
		}
		return head, found, err
	}
	if !found {
		return head, false, nil
	}
	if !api.ValidIdentity(head.ExecutionID) || head.Generation == 0 {
		return head, true, errors.New(config.Text("remote.credential_head_damaged"))
	}
	return head, true, nil
}

func withCredentialLock(home string, c Credential, name string, fn func() error) error {
	if !api.ValidIdentity(c.ProjectID) || !api.ValidIdentity(c.TaskID) || !api.ValidIdentity(c.ExecutionID) {
		return errors.New("invalid execution credential identity")
	}
	dir := credentialDir(home, c.ServerURL, c.ProjectID, c.TaskID)
	if err := fs.EnsurePrivateDirectory(home, dir, true); err != nil {
		return err
	}
	return withExclusiveLock(home, filepath.Join(dir, name+".lock"), fn)
}

func (s *Session) SaveCredential(c Credential) error {
	if !evalCredentialHeadCheck(c.Generation == 0, false, 0, c.Generation, false) {
		return &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.credential_stale")}
	}
	return withCredentialLock(s.Home, c, "registry", func() error {
		dir := credentialDir(s.Home, c.ServerURL, c.ProjectID, c.TaskID)
		head, found, err := readCredentialHead(s.Home, dir)
		if err != nil {
			return err
		}
		if !found {

			data, exists, err := fs.ReadRegularFileIfExists(s.Home, filepath.Join(dir, "latest"))
			if err != nil {
				return err
			}
			if exists {
				id := strings.TrimSpace(string(data))
				if !api.ValidIdentity(id) {
					return errors.New(config.Text("remote.credential_head_damaged"))
				}
				previous, exists, err := readJSONIfExists[Credential](s.Home, filepath.Join(dir, id+".json"))
				if err != nil {
					return err
				}
				if exists {
					head = credentialHead{ExecutionID: previous.ExecutionID, Generation: previous.Generation}
					found = true
				}
			}
		}
		sameExec := !found || head.ExecutionID == c.ExecutionID
		headGen := uint64(0)
		if found {
			headGen = head.Generation
		}
		headRank, candRank := rankGenerations(headGen, c.Generation)
		headOK := evalCredentialHeadCheck(false, found, headGen, c.Generation, sameExec)
		saveNext, stepOK := stepClientCredential(
			clientcredential.State{File: clientcredential.CredFileAbsent, HeadGen: headRank},
			clientcredential.SaveNew{Gen: candRank, SameExecAsHead: sameExec},
		)
		if !headOK || !stepOK || !clientcredential.IsActive(saveNext, clientCredentialParams) {
			return &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.credential_stale")}
		}
		if err := WriteCredential(s.Home, c); err != nil {
			return err
		}
		if err := writeJSON(s.Home, filepath.Join(dir, "latest-generation"), credentialHead{ExecutionID: c.ExecutionID, Generation: c.Generation}); err != nil {
			return err
		}
		if clientcredential.IsLatest(saveNext, clientCredentialParams) {
			return fs.WriteTextAtomic(s.Home, filepath.Join(dir, "latest"), c.ExecutionID+"\n", true)
		}
		return nil
	})
}

func WriteCredential(home string, c Credential) error {
	return withCredentialLock(home, c, c.ExecutionID, func() error {
		dir := credentialDir(home, c.ServerURL, c.ProjectID, c.TaskID)
		released, err := fs.RegularFileExists(home, filepath.Join(dir, c.ExecutionID+".released"))
		if err != nil {
			return err
		}
		if released {
			stepClientCredential(
				clientcredential.State{File: clientcredential.CredFileReleased, Retained: true},
				clientcredential.MergeWrite{IdMatch: true, Sess: sessStageOf(c.Session), SessCompatible: true},
			)
			return ErrCredentialReleased
		}
		path := filepath.Join(dir, c.ExecutionID+".json")
		old, exists, err := readJSONIfExists[Credential](home, path)
		if err != nil {
			if isJSONDecodeError(err) {
				return errors.New("execution credential is damaged")
			}
			return err
		}
		if exists {
			oldState := clientcredential.State{
				File:          clientcredential.CredFileActive,
				ExecGen:       1,
				HeadGen:       1,
				Lost:          old.Lost,
				Delivered:     len(old.Delivered) > 0,
				StopAttempted: len(old.StopAttempts) > 0,
				SessionStage:  sessStageOf(old.Session),
			}
			if old.ResourceKind != c.ResourceKind || old.ProjectID != c.ProjectID || old.TaskID != c.TaskID || old.ExecutionID != c.ExecutionID || old.Generation != c.Generation || old.Token != c.Token || old.ClientID != c.ClientID || old.ServerURL != c.ServerURL {
				stepClientCredential(oldState, clientcredential.MergeWrite{IdMatch: false, Sess: sessStageOf(c.Session), SessCompatible: true})
				return errors.New("immutable execution credential conflict")
			}
			if old.RenewedAt.After(c.RenewedAt) {
				c.RenewedAt = old.RenewedAt
			}
			if c.AgentPID != 0 && old.AgentPID != 0 && c.AgentPID != old.AgentPID {
				stepClientCredential(oldState, clientcredential.MergeWrite{IdMatch: false, Sess: sessStageOf(c.Session), SessCompatible: true})
				return errors.New("managed process identity conflict")
			}
			if c.AgentPID == 0 {
				c.AgentPID = old.AgentPID
			}
			for _, pair := range [][2]*string{{&c.SharedWorktreeID, &old.SharedWorktreeID}, {&c.AuthorityExecutionID, &old.AuthorityExecutionID}, {&c.AgentStart, &old.AgentStart}, {&c.BootID, &old.BootID}, {&c.Window, &old.Window}, {&c.Worktree, &old.Worktree}, {&c.ProjectDir, &old.ProjectDir}, {&c.Branch, &old.Branch}, {&c.BaseCommit, &old.BaseCommit}, {&c.CodeMode, &old.CodeMode}} {
				if *pair[0] != "" && *pair[1] != "" && *pair[0] != *pair[1] {
					stepClientCredential(oldState, clientcredential.MergeWrite{IdMatch: false, Sess: sessStageOf(c.Session), SessCompatible: true})
					return errors.New("managed agent identity conflict")
				}
				if *pair[0] == "" {
					*pair[0] = *pair[1]
				}
			}
			switch evalCredentialSessionMerge(c.Session, old.Session) {
			case clientlocalguards.SessionMergeActionUseOld:
				c.Session = old.Session
			case clientlocalguards.SessionMergeActionKeepCurrent:
			default:
				stepClientCredential(oldState, clientcredential.MergeWrite{IdMatch: true, Sess: sessStageOf(c.Session), SessCompatible: false})
				return errors.New("managed agent session conflict")
			}
			nextState, ok := stepClientCredential(oldState, clientcredential.MergeWrite{
				IdMatch:        true,
				NewLost:        c.Lost,
				NewDelivered:   len(c.Delivered) > 0,
				NewStop:        len(c.StopAttempts) > 0,
				Sess:           sessStageOf(c.Session),
				SessCompatible: true,
			})
			if !ok {
				return errors.New("execution credential merge refused")
			}
			c.Lost = nextState.Lost
			if c.LostReason == "" {
				c.LostReason = old.LostReason
			}
			for _, target := range old.StopAttempts {
				perTarget, ok := stepClientCredential(
					clientcredential.State{
						File:          clientcredential.CredFileActive,
						ExecGen:       1,
						HeadGen:       1,
						StopAttempted: true,
						SessionStage:  sessStageOf(old.Session),
					},
					clientcredential.MergeWrite{
						IdMatch:        true,
						NewStop:        slices.Contains(c.StopAttempts, target),
						Sess:           sessStageOf(c.Session),
						SessCompatible: true,
					},
				)
				if ok && perTarget.StopAttempted && !slices.Contains(c.StopAttempts, target) {
					c.StopAttempts = append(c.StopAttempts, target)
				}
			}
			if c.StopResult == "" {
				c.StopResult = old.StopResult
			}
			for _, id := range old.Delivered {
				perID, ok := stepClientCredential(
					clientcredential.State{
						File:         clientcredential.CredFileActive,
						ExecGen:      1,
						HeadGen:      1,
						Delivered:    true,
						SessionStage: sessStageOf(old.Session),
					},
					clientcredential.MergeWrite{
						IdMatch:        true,
						NewDelivered:   slices.Contains(c.Delivered, id),
						Sess:           sessStageOf(c.Session),
						SessCompatible: true,
					},
				)
				if ok && perID.Delivered && !slices.Contains(c.Delivered, id) {
					c.Delivered = append(c.Delivered, id)
				}
			}
		}
		return writeJSONIndent(home, path, c)
	})
}

type CredentialRemovalOptions struct {
	Check            func(Credential) error
	PreserveRetained bool
}

func RemoveCredential(home string, c Credential, options ...CredentialRemovalOptions) error {
	if len(options) > 1 {
		return errors.New(config.Text("host.forget_removal_options"))
	}
	var opts CredentialRemovalOptions
	if len(options) == 1 {
		opts = options[0]
	}
	return withCredentialLock(home, c, "registry", func() error {
		return withCredentialLock(home, c, c.ExecutionID, func() error {
			dir := credentialDir(home, c.ServerURL, c.ProjectID, c.TaskID)
			previous, found, err := fs.ReadRegularFileIfExists(home, filepath.Join(dir, c.ExecutionID+".json"))
			if err != nil {
				return err
			}
			released, err := fs.RegularFileExists(home, filepath.Join(dir, c.ExecutionID+".released"))
			if err != nil {
				return err
			}
			latest, latestFound, err := fs.ReadRegularFileIfExists(home, filepath.Join(dir, "latest"))
			if err != nil {
				return err
			}
			latestPointsHere := latestFound && strings.TrimSpace(string(latest)) == c.ExecutionID
			head, headFound, headErr := readCredentialHead(home, dir)
			retained := c
			remState := projectCredentialFileState(found, released && !found)
			remState.LatestPointsHere = latestPointsHere
			if found {
				if err := json.Unmarshal(previous, &retained); err != nil {
					return err
				}
				remState.Lost = retained.Lost
				remState.Delivered = len(retained.Delivered) > 0
				remState.StopAttempted = len(retained.StopAttempts) > 0
				remState.SessionStage = sessStageOf(retained.Session)
				if headFound && headErr == nil {
					remState.HeadGen, remState.ExecGen = rankGenerations(head.Generation, retained.Generation)
				} else {
					remState.ExecGen, remState.HeadGen = 1, 1
				}
				if retained.ExecutionID != c.ExecutionID || retained.Generation != c.Generation {
					stepClientCredential(
						remState,
						clientcredential.Remove{IdMatch: false, CheckOk: true, PreserveRetained: opts.PreserveRetained},
					)
					return errors.New("execution history identity conflict")
				}
			} else if headFound && headErr == nil {
				remState.HeadGen, _ = rankGenerations(head.Generation, c.Generation)
			}
			if opts.Check != nil {
				if err := opts.Check(retained); err != nil {
					stepClientCredential(remState, clientcredential.Remove{IdMatch: true, CheckOk: false, PreserveRetained: opts.PreserveRetained})
					return err
				}
			}
			next, ok := stepClientCredential(remState, clientcredential.Remove{IdMatch: true, CheckOk: true, PreserveRetained: opts.PreserveRetained})
			if !ok {
				return errors.New("execution credential removal refused")
			}
			replace := found && clientcredential.ShouldReplaceRetained(next, clientCredentialParams)
			if err := retainExecution(home, retained, replace); err != nil {
				return err
			}
			if clientcredential.IsReleased(next, clientCredentialParams) {
				if err := fs.WriteTextAtomic(home, filepath.Join(dir, c.ExecutionID+".released"), "released\n", true); err != nil {
					return err
				}
			}
			if !clientcredential.IsActive(next, clientCredentialParams) {
				if _, err := fs.RemoveRegularFileIfExists(home, filepath.Join(dir, c.ExecutionID+".json")); err != nil {
					return err
				}
			}
			if latestFound && latestPointsHere && !next.LatestPointsHere {
				_, err = fs.RemoveRegularFileIfExists(home, filepath.Join(dir, "latest"))
			}
			return err
		})
	})
}

func sessionReferenceAdvances(previous, next string) bool {
	return previous != "" && !strings.ContainsAny(previous, " \t\r\n") && strings.HasPrefix(next, previous+" ") && strings.TrimSpace(strings.TrimPrefix(next, previous+" ")) != "" && !strings.ContainsAny(next, "\r\n")
}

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

func (c Credential) StopUnfinished() bool {
	return evalStopUnfinishedCheck(c)
}

func (c Credential) StoppedSafely() bool {
	return gcCheck(clientgcadmission.StoppedSafely{
		Lost: c.Lost, Task: c.ResourceKind == "", ZeroPid: c.AgentPID == 0,
		Window: c.Window != "", Session: c.Session != "", StoppedTarget: c.StopResult == "stopped: "+c.StopTarget(),
		Unfinished: c.StopUnfinished(),
	})
}

func (s *Session) MutationCredential(task string) (Credential, bool, error) {
	id, err := board.NormalizeTaskID(task)
	if err != nil {
		return Credential{}, false, err
	}
	value, found, err := s.Credential(id)
	if err != nil {
		return value, found, err
	}
	execution := os.Getenv(EnvExecutionID)
	if execution != "" {
		if !api.ValidIdentity(execution) {
			return Credential{}, false, &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.fixed_execution_ended", execution, id)}
		}
		released, err := fs.RegularFileExists(s.Home, filepath.Join(credentialDir(s.Home, s.ServerURL, s.Info.ID, id), execution+".released"))
		if err != nil {
			return Credential{}, false, err
		}
		if released {
			return Credential{}, false, &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.fixed_execution_ended", execution, id)}
		}
	}
	if found && value.Lost {
		return Credential{}, false, &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.fixed_execution_ended", value.ExecutionID, id)}
	}
	return value, found, nil
}

type ExecutionContext struct {
	ServerURL   string `json:"server_url"`
	ClientID    string `json:"client_id"`
	ProjectID   string `json:"project_id"`
	ExecutionID string `json:"execution_id"`
	AgentPID    int    `json:"agent_pid,omitzero"`
	AgentStart  string `json:"agent_start,omitempty"`
	BootID      string `json:"boot_id,omitempty"`
	Window      string `json:"window,omitempty"`
	Session     string `json:"session,omitempty"`

	ProjectDir string `json:"project_dir,omitempty"`

	Tasks []string `json:"tasks,omitempty"`
}

func executionContextPath(home, serverURL, project, execution string) string {
	return filepath.Join(home, "sessions", projectNamespace(serverURL, project), execution+".json")
}

func SaveExecutionContext(home string, value ExecutionContext) error {
	if !api.ValidIdentity(value.ProjectID) || !api.ValidIdentity(value.ExecutionID) || !api.ValidIdentity(value.ClientID) {
		return errors.New("invalid local execution context")
	}
	for _, taskID := range value.Tasks {
		if !api.ValidIdentity(taskID) {
			return errors.New("invalid local execution context")
		}
	}
	value.Tasks = slices.Clone(value.Tasks)
	path := executionContextPath(home, value.ServerURL, value.ProjectID, value.ExecutionID)
	if err := fs.EnsurePrivateDirectory(home, filepath.Dir(path), true); err != nil {
		return err
	}
	return writeJSON(home, path, value)
}

func RefreshExecutionContext(home string, c *Credential) error {
	if c.ResourceKind != "group" {
		return nil
	}
	value, found, err := readJSONIfExists[ExecutionContext](home, executionContextPath(home, c.ServerURL, c.ProjectID, c.ExecutionID))
	if err != nil {
		return err
	}
	if found {
		if value.ServerURL != c.ServerURL || value.ClientID != c.ClientID || value.ProjectID != c.ProjectID || value.ExecutionID != c.ExecutionID {
			return errors.New("local execution context identity conflict")
		}
	} else {

		credentials, err := Credentials(home)
		if err != nil {
			return err
		}
		for _, other := range credentials {
			if other.ResourceKind == "" && other.ProjectID == c.ProjectID && other.ExecutionID == c.ExecutionID && other.ServerURL == c.ServerURL && other.ClientID == c.ClientID {
				value = ExecutionContext{AgentPID: other.AgentPID, AgentStart: other.AgentStart, BootID: other.BootID, Window: other.Window, Session: other.Session, ProjectDir: other.ProjectDir}
				break
			}
		}
	}
	if c.AgentPID == 0 {
		c.AgentPID = value.AgentPID
	}
	for _, pair := range [][2]*string{{&c.AgentStart, &value.AgentStart}, {&c.BootID, &value.BootID}, {&c.Window, &value.Window}, {&c.Session, &value.Session}, {&c.ProjectDir, &value.ProjectDir}} {
		if *pair[0] == "" {
			*pair[0] = *pair[1]
		}
	}
	return nil
}

type RetainedExecution struct {
	ServerURL   string `json:"server_url"`
	ClientID    string `json:"client_id"`
	ProjectID   string `json:"project_id"`
	TaskID      string `json:"task_id"`
	ExecutionID string `json:"execution_id"`
	Generation  uint64 `json:"generation"`
	Session     string `json:"session,omitempty"`
	Window      string `json:"window,omitempty"`
	Worktree    string `json:"worktree,omitempty"`
	Branch      string `json:"branch,omitempty"`
	BaseCommit  string `json:"base_commit,omitempty"`
}

func retainExecution(home string, c Credential, replace bool) error {
	if c.ResourceKind != "" {
		return nil
	}
	path := filepath.Join(home, "retained-executions", projectNamespace(c.ServerURL, c.ProjectID), c.TaskID, c.ExecutionID+".json")
	if err := fs.EnsurePrivateDirectory(home, filepath.Dir(path), true); err != nil {
		return err
	}
	if !replace {
		_, found, err := fs.ReadRegularFileIfExists(home, path)
		if err != nil || found {
			return err
		}
	}
	value := RetainedExecution{ServerURL: c.ServerURL, ClientID: c.ClientID, ProjectID: c.ProjectID, TaskID: c.TaskID, ExecutionID: c.ExecutionID, Generation: c.Generation, Session: c.Session, Window: c.Window, Worktree: c.Worktree, Branch: c.Branch, BaseCommit: c.BaseCommit}
	return writeJSON(home, path, value)
}

func (s *Session) Retained(task api.Task) (RetainedExecution, error) {
	return s.retained(task, false)
}

func (s *Session) RetainedForDismiss(task api.Task) (RetainedExecution, error) {
	if task.SharedWorktreeID != "" {
		return RetainedExecution{}, sharedConflict()
	}
	return s.retained(task, true)
}

func (s *Session) retained(task api.Task, dismiss bool) (RetainedExecution, error) {
	var value RetainedExecution
	switch evalRetainedClaimCheck(task, s.Client.ClientID()) {
	case clientlocalguards.ClaimCheckVerdictNoClaim:
		return value, LocalExecutionRefused(RefusalNoClaim, task.TaskID)
	case clientlocalguards.ClaimCheckVerdictInvalidTaskId:
		return value, LocalExecutionRefused(RefusalInvalidIdentity, RefusalText("label_task_id"), quoted(task.TaskID))
	case clientlocalguards.ClaimCheckVerdictInvalidClaimExecId:
		return value, LocalExecutionRefused(RefusalInvalidIdentity, RefusalText("label_claim_execution_id"), quoted(task.Claim.ExecutionID))
	case clientlocalguards.ClaimCheckVerdictForeignClient:
		return value, LocalExecutionRefused(RefusalForeignClient, task.Claim.ClientID, s.Client.ClientID())
	}
	bound := os.Getenv(EnvExecutionID)
	coordinator := os.Getenv(EnvCoordinatorExecutionID)
	var credential Credential
	var found bool
	var err error
	switch evalRetainedBindingCheck(dismiss, bound, task.Claim.ExecutionID, coordinator) {
	case clientlocalguards.BindingCheckVerdictRefuseBoundConflict:
		return value, LocalExecutionRefused(RefusalBoundExecution, bound, task.Claim.ExecutionID, coordinator)
	case clientlocalguards.BindingCheckVerdictRefuseBoundNonDismiss, clientlocalguards.BindingCheckVerdictRefuseBoundCoordMismatch:
		return value, LocalExecutionRefused(RefusalBoundExecution, bound, task.Claim.ExecutionID, RefusalValue(coordinator))
	case clientlocalguards.BindingCheckVerdictCheckCoordinator:
		if err := s.allowCoordinator(task.TaskID, task.Text, task.Claim.ExecutionID, bound); err != nil {
			return value, err
		}

		credential, found, err = s.credentialFor(task.TaskID, task.Claim.ExecutionID)
	case clientlocalguards.BindingCheckVerdictLookupOwn:
		credential, found, err = s.Credential(task.TaskID)
	}
	if err != nil {
		return value, err
	}
	credMatches := found && credential.ExecutionID == task.Claim.ExecutionID && credential.Generation == task.Claim.Generation
	if credMatches && evalRetainedSourceCheck(true, false, false) == clientlocalguards.RetainedSourceVerdictUseCredential {
		return RetainedExecution{ServerURL: credential.ServerURL, ClientID: credential.ClientID, ProjectID: credential.ProjectID, TaskID: credential.TaskID, ExecutionID: credential.ExecutionID, Generation: credential.Generation, Session: credential.Session, Window: credential.Window, Worktree: credential.Worktree, Branch: credential.Branch, BaseCommit: credential.BaseCommit}, nil
	}
	path := filepath.Join(s.Home, "retained-executions", projectNamespace(s.ServerURL, s.Info.ID), task.TaskID, task.Claim.ExecutionID+".json")
	data, err := fs.ReadRegularFile(s.Home, path)
	if err != nil {
		return value, err
	}
	decoded := json.Unmarshal(data, &value) == nil
	fieldsMatch := decoded && value.ServerURL == s.ServerURL && value.ClientID == s.Client.ClientID() && value.ProjectID == s.Info.ID && value.TaskID == task.TaskID && value.ExecutionID == task.Claim.ExecutionID && value.Generation == task.Claim.Generation
	if evalRetainedSourceCheck(false, decoded, fieldsMatch) != clientlocalguards.RetainedSourceVerdictUseRetainedFile {
		return RetainedExecution{}, LocalExecutionRefused(RefusalRetainedMismatch, path, task.Claim.ExecutionID, task.Claim.Generation)
	}
	return value, nil
}

func (s *Session) SceneIsLocal(task string, claim *api.ClaimView, window, session string) bool {
	if window == "" || session == "" {
		return false
	}
	local, err := s.Retained(api.Task{TaskID: task, Claim: claim})
	return err == nil && local.Window == window && local.Session == session
}

const (
	RefusalNoClaim               = "no_claim"
	RefusalInvalidIdentity       = "invalid_identity"
	RefusalForeignClient         = "foreign_client"
	RefusalBoundExecution        = "bound_execution"
	RefusalCoordinatorStandalone = "coordinator_standalone"
	RefusalCoordinatorHolder     = "coordinator_not_holder"
	RefusalRetainedMismatch      = "retained_mismatch"
	RefusalSceneMismatch         = "scene_mismatch"
	RefusalSelfClaimed           = "self_claimed"
	RefusalRecordMismatch        = "record_mismatch"
	RefusalSessionInvalid        = "session_invalid"
	RefusalTaskChanged           = "task_changed"
	RefusalPaneStale             = "pane_stale"
)

const (
	reasonMissing           = "missing"
	reasonNotGroup          = "not_group"
	reasonLost              = "lost"
	reasonMismatch          = "mismatch"
	reasonDamaged           = "damaged"
	reasonUnreadable        = "unreadable"
	reasonSessionInvalidID  = "session_invalid_id"
	reasonSessionUnreadable = "session_unreadable"
	reasonSessionMissing    = "session_missing"
	reasonSessionDamaged    = "session_damaged"
	reasonSessionMismatch   = "session_mismatch"
	reasonNotInPlan         = "not_in_plan"
)

func RefusalText(name string, args ...any) string {
	return config.Text("remote.local_execution."+name, args...)
}

func reasonText(name string, args ...any) string {
	return RefusalText("reason_"+name, args...)
}

func LocalExecutionRefused(condition string, args ...any) error {
	return errors.New(config.Text("remote.local_execution_refused", config.Text("remote.local_execution_required"), RefusalText(condition, args...)))
}

func RefusalValue(value string) string {
	if value == "" {
		return RefusalText("value_empty")
	}
	return value
}

func (s *Session) allowCoordinator(task string, text string, claimExecution, bound string) error {
	coordinator := os.Getenv(EnvCoordinatorExecutionID)
	if coordinator == "" || coordinator != bound {
		return LocalExecutionRefused(RefusalBoundExecution, bound, claimExecution, RefusalValue(coordinator))
	}
	group := board.TaskGroupFrom(text)
	if group == "" {
		return s.allowCoordinatorStandalone(task, bound)
	}
	credential, found, err := s.credentialFor(group, bound)
	switch evalCoordinatorGroupCheck(err, found, credential.ResourceKind, credential.Lost) {
	case clientlocalguards.CoordGroupVerdictAllow:
		return nil
	case clientlocalguards.CoordGroupVerdictMismatch:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonMismatch))
	case clientlocalguards.CoordGroupVerdictDamaged:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonDamaged))
	case clientlocalguards.CoordGroupVerdictUnreadable:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonUnreadable))
	case clientlocalguards.CoordGroupVerdictMissing:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonMissing))
	case clientlocalguards.CoordGroupVerdictNotGroup:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonNotGroup))
	default:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonLost, RefusalValue(credential.LostReason)))
	}
}

func (s *Session) allowCoordinatorStandalone(task, bound string) error {
	execIDValid := api.ValidIdentity(bound)
	var data []byte
	var found bool
	var readErr error
	if execIDValid {
		path := executionContextPath(s.Home, s.ServerURL, s.Info.ID, bound)
		data, found, readErr = fs.ReadRegularFileIfExists(s.Home, path)
	}
	var ctx ExecutionContext
	decoded := execIDValid && readErr == nil && found && json.Unmarshal(data, &ctx) == nil
	identityMatch := decoded &&
		ctx.ServerURL == s.ServerURL &&
		ctx.ClientID == s.Client.ClientID() &&
		ctx.ProjectID == s.Info.ID &&
		ctx.ExecutionID == bound
	inPlan := identityMatch && slices.Contains(ctx.Tasks, task)
	switch evalCoordinatorStandaloneCheck(execIDValid, readErr != nil, found, decoded, identityMatch, inPlan) {
	case clientlocalguards.CoordStandaloneVerdictAllow:
		return nil
	case clientlocalguards.CoordStandaloneVerdictInvalidExecId:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonSessionInvalidID))
	case clientlocalguards.CoordStandaloneVerdictUnreadable:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonSessionUnreadable))
	case clientlocalguards.CoordStandaloneVerdictMissing:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonSessionMissing))
	case clientlocalguards.CoordStandaloneVerdictDamaged:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonSessionDamaged))
	case clientlocalguards.CoordStandaloneVerdictMismatch:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonSessionMismatch))
	default:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonNotInPlan))
	}
}

func quoted(value string) string { return fmt.Sprintf("%q", value) }
