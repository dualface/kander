package remote

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientcredential"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
)

// ErrCredentialReleased prevents a delayed launcher or renewal from recreating
// an execution record after completion removed it.
var ErrCredentialReleased = errors.New("execution credential was released")

type credentialHead struct {
	ExecutionID string `json:"execution_id"`
	Generation  uint64 `json:"generation"`
}

func readCredentialHead(home, dir string) (head credentialHead, found bool, err error) {
	data, found, err := fs.ReadRegularFileIfExists(home, filepath.Join(dir, "latest-generation"))
	if err != nil || !found {
		return head, found, err
	}
	if err := json.Unmarshal(data, &head); err != nil || !api.ValidIdentity(head.ExecutionID) || head.Generation == 0 {
		return head, true, errors.New(config.Text("remote.credential_head_damaged"))
	}
	return head, true, nil
}

func withCredentialLock(home string, c Credential, name string, fn func() error) (err error) {
	if !api.ValidIdentity(c.ProjectID) || !api.ValidIdentity(c.TaskID) || !api.ValidIdentity(c.ExecutionID) {
		return errors.New("invalid execution credential identity")
	}
	dir := credentialDir(home, c.ServerURL, c.ProjectID, c.TaskID)
	if err := fs.EnsurePrivateDirectory(home, dir, true); err != nil {
		return err
	}
	file, err := fs.OpenLockFile(home, filepath.Join(dir, name+".lock"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	lock, err := fs.LockExclusive(file)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	return fn()
}

// SaveCredential serializes the latest pointer with release. The lock order is
// task registry, then execution, so an old release cannot erase a newer pointer.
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
			// Upgrade the earlier prototype's pointer without guessing its epoch.
			data, exists, err := fs.ReadRegularFileIfExists(s.Home, filepath.Join(dir, "latest"))
			if err != nil {
				return err
			}
			if exists {
				id := strings.TrimSpace(string(data))
				if !api.ValidIdentity(id) {
					return errors.New(config.Text("remote.credential_head_damaged"))
				}
				data, exists, err = fs.ReadRegularFileIfExists(s.Home, filepath.Join(dir, id+".json"))
				if err != nil {
					return err
				}
				if exists {
					var previous Credential
					if err := json.Unmarshal(data, &previous); err != nil {
						return err
					}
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
		data, err := json.Marshal(credentialHead{ExecutionID: c.ExecutionID, Generation: c.Generation})
		if err != nil {
			return err
		}
		// Keep the maximum generation after release. A delayed initial save must
		// not resurrect an older interactive pointer after the successor exits.
		if err := fs.WriteTextAtomic(s.Home, filepath.Join(dir, "latest-generation"), string(data), true); err != nil {
			return err
		}
		if clientcredential.IsLatest(saveNext, clientCredentialParams) {
			return fs.WriteTextAtomic(s.Home, filepath.Join(dir, "latest"), c.ExecutionID+"\n", true)
		}
		return nil
	})
}

// WriteCredential merges independently observed launcher and worker facts under
// an execution lock. A renewal never erases the PID, delivered request IDs or
// the irreversible lost-lease state recorded by another process.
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
		oldBytes, exists, err := fs.ReadRegularFileIfExists(home, path)
		if err != nil {
			return err
		}
		if exists {
			var old Credential
			if err := json.Unmarshal(oldBytes, &old); err != nil {
				return errors.New("execution credential is damaged")
			}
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
			for _, pair := range [][2]*string{{&c.AuthorityExecutionID, &old.AuthorityExecutionID}, {&c.AgentStart, &old.AgentStart}, {&c.BootID, &old.BootID}, {&c.Window, &old.Window}, {&c.Worktree, &old.Worktree}, {&c.ProjectDir, &old.ProjectDir}, {&c.Branch, &old.Branch}, {&c.BaseCommit, &old.BaseCommit}, {&c.CodeMode, &old.CodeMode}} {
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
		data, err := json.MarshalIndent(c, "", "  ")
		if err != nil {
			return err
		}
		return fs.WriteTextAtomic(home, path, string(data)+"\n", true)
	})
}

// CredentialRemovalOptions specializes removal for offline cleanup without changing normal
// release semantics. Check runs under both credential locks against the latest saved record.
type CredentialRemovalOptions struct {
	Check            func(Credential) error
	PreserveRetained bool
}

// RemoveCredential leaves a release tombstone before removing the secret. A late write cannot
// resurrect the credential, even after a worker restart. At most one options value is allowed.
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
			// If .json still exists on disk (even after a crash following .released),
			// treat the slot as active so identity checks and file cleanup both run.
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

// Session discovery only fills a previously missing reference for the same
// agent. A delayed heartbeat cannot erase it or replace a known reference.
func sessionReferenceAdvances(previous, next string) bool {
	return previous != "" && !strings.ContainsAny(previous, " \t\r\n") && strings.HasPrefix(next, previous+" ") && strings.TrimSpace(strings.TrimPrefix(next, previous+" ")) != "" && !strings.ContainsAny(next, "\r\n")
}
