package server

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/servergcroster"
)

// Server GC staged roster eligibility, dry-run gating, crash-safe deletion
// ordering (head.json before parts/*.json for integration rosters), and
// skip-vs-kept classification are decided by the generated kernel in
// internal/statemachine/servergcroster
// (formal/KanderFormal/Machines/ServerGCRoster.lean).

// gcRosterBatch is how many staged roster candidates one project-lock hold
// inspects, so a large backlog never blocks the project's requests for long.
var gcRosterBatch = 100

var (
	serverGCRosterParams servergcroster.Params

	// Test hook allows refinement and guard negative-control tests to observe
	// or wrap production kernel transitions without duplicating shell logic.
	serverGCRosterStepFunc = servergcroster.Step

	// rosterRemoveStep, when a test sets it, runs before each staged roster
	// file or directory removal and may fail it.
	rosterRemoveStep = func(string) error { return nil }
)

func stepServerGCRoster(s servergcroster.State, e servergcroster.Event) (servergcroster.State, bool) {
	return serverGCRosterStepFunc(s, e, serverGCRosterParams)
}

// admitRosterPass asks the kernel whether a roster GC batch may proceed under
// the current import-pending, pending-transaction, and lock-busy barriers.
func admitRosterPass(importErr, txErr error) error {
	lockBusy := txErr != nil && board.LockBusy(txErr)
	st, ok := stepServerGCRoster(servergcroster.Initial(serverGCRosterParams), servergcroster.Evaluate{
		Kind:       servergcroster.RosterKindPublication,
		ImportPend: importErr != nil,
		TxPending:  txErr != nil && !lockBusy,
		LockBusy:   lockBusy,
		AgeDue:     true,
	})
	if !ok || servergcroster.IsStopped(st, serverGCRosterParams) {
		if importErr != nil {
			return importErr
		}
		if txErr != nil {
			return txErr
		}
		return errors.New("staged rosters: kernel refused roster gc pass")
	}
	if importErr != nil || txErr != nil {
		return errors.New("staged rosters: kernel admitted a blocked roster gc pass")
	}
	return nil
}

// lockRosterBoardNoWait takes the exclusive board lock without waiting and
// checks that no board transaction waits for recovery (trying journal.lock
// without waiting). A held board or journal lock returns board.lock_busy.
func lockRosterBoardNoWait(boardRoot string) (func() error, error) {
	unlock, err := board.TryLockBoardNoWait(boardRoot)
	if err == nil || board.LockBusy(err) {
		return unlock, err
	}
	return nil, gcPendingRosterTransaction(err)
}

func gcPendingRosterTransaction(err error) error {
	return errors.New("staged rosters kept while a board transaction waits for recovery. The running server finishes it once the cause is fixed, or replays it at its next start if stopped. Run gc again after recovery: " + err.Error())
}

func rosterStageError(err error) string {
	switch {
	case board.LockBusy(err):
		return "staged rosters skipped, board.lock_busy: " + err.Error()
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return "staged rosters stopped: " + err.Error()
	}
	return "staged rosters: " + err.Error()
}

type rosterCandidate struct {
	kind       servergcroster.RosterKind
	rel        string
	abs        string
	segments   []string
	preDamaged string
}

func (c rosterCandidate) rootName() string {
	if c.kind == servergcroster.RosterKindIntegration {
		return integrationRostersRoot
	}
	return publicationRostersRoot
}

type rosterFileEntry struct {
	rel  string
	abs  string
	size int64
}

type rosterInspection struct {
	hasHead     bool
	headRel     string
	headAbs     string
	headSize    int64
	hasPartsDir bool
	parts       []rosterFileEntry
	latestMod   time.Time
	totalFiles  int
	totalBytes  int64
	damaged     bool
	reason      string
}

type activeIntegrationBinding struct {
	active     bool
	target     string
	digest     string
	group      string
	clientHash string
	generation string
}

func (b activeIntegrationBinding) matches(segments []string) bool {
	return b.active &&
		len(segments) == integrationRosterDepth &&
		segments[0] == b.target &&
		segments[1] == b.digest &&
		segments[2] == b.group &&
		segments[3] == b.clientHash &&
		segments[4] == b.generation
}

// expireRosters reclaims expired, inactive staged roster directories under
// publication-rosters/ and integration-rosters/, one batch per NoWait
// project- and board-lock hold. Active or within-retention rosters are skipped
// without entering Rosters.Kept; only damaged/unexpected entries or removal
// failures enter Rosters.Kept.
func (g gcRun) expireRosters(ctx context.Context, target gcTarget, o gcOptions, project *api.ServerGCProject) {
	candidates := collectRosterCandidates(target.root, project)
	if len(candidates) == 0 {
		return
	}
	slices.SortFunc(candidates, func(a, b rosterCandidate) int { return strings.Compare(a.rel, b.rel) })
	pubFailed := false
	for start := 0; start < len(candidates); start += gcRosterBatch {
		if err := ctx.Err(); err != nil {
			project.Errors = append(project.Errors, rosterStageError(err))
			return
		}
		batch := candidates[start:min(start+gcRosterBatch, len(candidates))]
		if err := g.rosterBatch(target, o, batch, &pubFailed, project); err != nil {
			project.Errors = append(project.Errors, rosterStageError(err))
			return
		}
	}
}

func collectRosterCandidates(root string, project *api.ServerGCProject) []rosterCandidate {
	var out []rosterCandidate
	collectRosterTree(root, publicationRostersRoot, publicationRosterDepth, servergcroster.RosterKindPublication, &out, project)
	collectRosterTree(root, integrationRostersRoot, integrationRosterDepth, servergcroster.RosterKindIntegration, &out, project)
	return out
}

func collectRosterTree(root, base string, leafDepth int, kind servergcroster.RosterKind, out *[]rosterCandidate, project *api.ServerGCProject) {
	basePath := filepath.Join(root, servicePath(base))
	exists, err := fs.DirectoryExists(root, basePath)
	if err != nil {
		project.Errors = append(project.Errors, "staged rosters ("+base+"): "+err.Error())
		return
	}
	if !exists {
		return
	}
	walkRosterCandidates(root, basePath, base, nil, leafDepth, kind, out)
}

func walkRosterCandidates(root, dirPath, relSlash string, segments []string, leafDepth int, kind servergcroster.RosterKind, out *[]rosterCandidate) {
	if len(segments) == leafDepth {
		*out = append(*out, rosterCandidate{
			kind:     kind,
			rel:      relSlash,
			abs:      dirPath,
			segments: slices.Clone(segments),
		})
		return
	}
	entries, err := fs.ListDirectoryWithLinks(root, dirPath)
	if err != nil {
		*out = append(*out, rosterCandidate{
			kind:       kind,
			rel:        relSlash,
			abs:        dirPath,
			segments:   slices.Clone(segments),
			preDamaged: err.Error(),
		})
		return
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name, b.Name) })
	for _, entry := range entries {
		childPath := filepath.Join(dirPath, entry.Name)
		childRel := relSlash + "/" + entry.Name
		if entry.Kind != fs.KindDirectory {
			*out = append(*out, rosterCandidate{
				kind:       kind,
				rel:        childRel,
				abs:        childPath,
				segments:   append(slices.Clone(segments), entry.Name),
				preDamaged: "unexpected " + string(entry.Kind) + " in staged roster directory",
			})
			continue
		}
		walkRosterCandidates(root, childPath, childRel, append(slices.Clip(segments), entry.Name), leafDepth, kind, out)
	}
}

func (g gcRun) rosterBatch(target gcTarget, o gcOptions, batch []rosterCandidate, pubFailed *bool, project *api.ServerGCProject) error {
	unlock, err := target.lock()
	if err != nil {
		return err
	}
	defer unlock()
	boardUnlock, lockErr := lockRosterBoardNoWait(target.board)
	if err := admitRosterPass(importPending(target.root), lockErr); err != nil {
		if boardUnlock != nil {
			_ = boardUnlock()
		}
		return err
	}
	defer func() {
		if boardUnlock != nil {
			_ = boardUnlock()
		}
	}()

	var activePubs map[string]bool
	hasPub := slices.ContainsFunc(batch, func(c rosterCandidate) bool { return c.kind == servergcroster.RosterKindPublication })
	if hasPub && !*pubFailed {
		activePubs, err = loadActivePublicationHashes(target.root)
		if err != nil {
			*pubFailed = true
			project.Errors = append(project.Errors, "staged rosters (publication-rosters): cannot verify active publications: "+err.Error())
		}
	}

	type targetStatus struct {
		binding activeIntegrationBinding
		err     error
	}
	intCache := map[string]targetStatus{}
	lookupIntegration := func(targetID string) (activeIntegrationBinding, error) {
		if cached, ok := intCache[targetID]; ok {
			return cached.binding, cached.err
		}
		binding, err := loadIntegrationTargetBinding(target.root, targetID)
		intCache[targetID] = targetStatus{binding: binding, err: err}
		return binding, err
	}

	now := g.now()
	keep := func(id, reason string) {
		project.Rosters.Kept = append(project.Rosters.Kept, api.ServerGCKept{ID: id, Reason: reason})
	}

	for _, cand := range batch {
		if cand.kind == servergcroster.RosterKindPublication && *pubFailed {
			continue
		}
		var insp rosterInspection
		if cand.preDamaged != "" {
			insp.damaged = true
			insp.reason = cand.preDamaged
		} else {
			exists, err := fs.DirectoryExists(target.root, cand.abs)
			if err != nil {
				insp.damaged = true
				insp.reason = err.Error()
			} else if !exists {
				continue
			} else {
				insp = inspectRosterLeaf(target.root, cand)
			}
		}

		activeRef := false
		if !insp.damaged {
			if cand.kind == servergcroster.RosterKindPublication {
				activeRef = activePubs[cand.segments[0]]
			} else {
				binding, err := lookupIntegration(cand.segments[0])
				if err != nil {
					insp.damaged = true
					insp.reason = "cannot verify integration state: " + err.Error()
				} else {
					activeRef = binding.matches(cand.segments)
				}
			}
		}

		ageDue := !insp.damaged && !now.Before(insp.latestMod.Add(o.olderThan))
		st, ok := stepServerGCRoster(servergcroster.Initial(serverGCRosterParams), servergcroster.Evaluate{
			Kind:       cand.kind,
			HasHead:    insp.hasHead,
			ImportPend: false,
			TxPending:  false,
			LockBusy:   false,
			Damaged:    insp.damaged,
			ActiveRef:  activeRef,
			AgeDue:     ageDue,
			DryRun:     o.dryRun,
		})
		if !ok || servergcroster.IsStopped(st, serverGCRosterParams) {
			return errors.New("staged roster gc evaluation stopped by state machine")
		}
		if servergcroster.IsKept(st, serverGCRosterParams) {
			reason := insp.reason
			if reason == "" {
				reason = "staged roster kept by state machine"
			}
			keep(cand.rel, reason)
			continue
		}
		if servergcroster.IsSkipped(st, serverGCRosterParams) {
			continue
		}
		if servergcroster.IsPlanned(st, serverGCRosterParams) {
			project.Rosters.Rosters++
			project.Rosters.Files += insp.totalFiles
			project.Rosters.Bytes += insp.totalBytes
			continue
		}
		if !servergcroster.CanMutate(st, serverGCRosterParams) {
			keep(cand.rel, "staged roster deletion refused by state machine")
			continue
		}

		// Integration rosters MUST remove head.json before any parts/*.json.
		if servergcroster.CanDeleteHead(st, serverGCRosterParams) {
			if _, allowed := stepServerGCRoster(st, servergcroster.RemoveHead{Ok: true}); !allowed {
				keep(cand.rel, "staged roster head deletion refused by state machine")
				continue
			}
			headErr := removeRosterFile(target.root, insp.headRel, insp.headAbs)
			if headErr == nil {
				project.Rosters.Files++
				project.Rosters.Bytes += insp.headSize
			}
			next, ok := stepServerGCRoster(st, servergcroster.RemoveHead{Ok: headErr == nil})
			if !ok || servergcroster.IsKept(next, serverGCRosterParams) {
				reason := "staged roster head deletion refused by state machine"
				if headErr != nil {
					reason = headErr.Error()
				}
				keep(cand.rel, reason)
				continue
			}
			st = next
		}

		if !servergcroster.CanDeleteParts(st, serverGCRosterParams) {
			keep(cand.rel, "staged roster parts deletion refused by state machine")
			continue
		}
		if _, allowed := stepServerGCRoster(st, servergcroster.RemoveParts{Ok: true}); !allowed {
			keep(cand.rel, "staged roster parts deletion refused by state machine")
			continue
		}
		var partErr error
		for _, pf := range insp.parts {
			if err := removeRosterFile(target.root, pf.rel, pf.abs); err != nil {
				partErr = err
				break
			}
			project.Rosters.Files++
			project.Rosters.Bytes += pf.size
		}
		next, ok := stepServerGCRoster(st, servergcroster.RemoveParts{Ok: partErr == nil})
		if !ok || servergcroster.IsKept(next, serverGCRosterParams) {
			reason := "staged roster parts deletion refused by state machine"
			if partErr != nil {
				reason = partErr.Error()
			}
			keep(cand.rel, reason)
			continue
		}
		st = next

		if !servergcroster.CanFinishClean(st, serverGCRosterParams) {
			keep(cand.rel, "staged roster directory cleanup refused by state machine")
			continue
		}
		if _, allowed := stepServerGCRoster(st, servergcroster.FinishClean{Ok: true}); !allowed {
			keep(cand.rel, "staged roster directory cleanup refused by state machine")
			continue
		}
		cleanErr := removeRosterLeafDirs(target.root, cand, insp.hasPartsDir)
		next, ok = stepServerGCRoster(st, servergcroster.FinishClean{Ok: cleanErr == nil})
		if ok && servergcroster.IsRemoved(next, serverGCRosterParams) {
			project.Rosters.Rosters++
			continue
		}
		reason := "staged roster directory cleanup refused by state machine"
		if cleanErr != nil {
			reason = cleanErr.Error()
		}
		keep(cand.rel, reason)
	}
	return nil
}

func inspectRosterLeaf(root string, cand rosterCandidate) rosterInspection {
	var insp rosterInspection
	allowHead := cand.kind == servergcroster.RosterKindIntegration
	var leafGen uint64
	if allowHead {
		if !validIntegrationLeafSegments(cand.segments) {
			insp.damaged = true
			insp.reason = "invalid integration roster directory path"
			return insp
		}
		leafGen, _ = strconv.ParseUint(cand.segments[4], 10, 64)
	} else {
		if !validPublicationLeafSegments(cand.segments) {
			insp.damaged = true
			insp.reason = "invalid publication roster directory path"
			return insp
		}
	}

	entries, err := fs.ListDirectoryWithLinks(root, cand.abs)
	if err != nil {
		insp.damaged = true
		insp.reason = err.Error()
		return insp
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name, b.Name) })

	var hasFile bool
	recordFile := func(size int64, mod time.Time) {
		if !hasFile || mod.After(insp.latestMod) {
			insp.latestMod = mod
		}
		hasFile = true
		insp.totalFiles++
		insp.totalBytes += size
	}

	var (
		head           integrationRosterHead
		remnants       []rosterFileEntry
		intPartIndices map[uint64]bool
		intPartsSeen   bool
		intPartsCount  uint64
		intPartsActor  string
		intPartsExec   string
	)

	for _, entry := range entries {
		childAbs := filepath.Join(cand.abs, entry.Name)
		childRel := cand.rel + "/" + entry.Name
		switch {
		case allowHead && entry.Kind == fs.KindFile && entry.Name == "head.json":
			data, size, mod, found, err := readRegularFileWithMeta(root, childAbs)
			if err != nil {
				insp.damaged = true
				insp.reason = err.Error()
				return insp
			}
			if found {
				if err := validateStagedIntegrationHead(data, cand.segments, leafGen, &head); err != nil {
					insp.damaged = true
					insp.reason = err.Error()
					return insp
				}
				insp.hasHead = true
				insp.headRel = childRel
				insp.headAbs = childAbs
				insp.headSize = size
				recordFile(size, mod)
			}
		case allowHead && entry.Kind == fs.KindFile && isAllowedLeafRemnant(cand.rel, entry.Name, true):
			size, mod, found, err := statRegularFile(root, childAbs)
			if err != nil {
				insp.damaged = true
				insp.reason = err.Error()
				return insp
			}
			if found {
				remnants = append(remnants, rosterFileEntry{rel: childRel, abs: childAbs, size: size})
				recordFile(size, mod)
			}
		case entry.Kind == fs.KindDirectory && entry.Name == "parts":
			insp.hasPartsDir = true
			parts, err := fs.ListDirectoryWithLinks(root, childAbs)
			if err != nil {
				insp.damaged = true
				insp.reason = err.Error()
				return insp
			}
			slices.SortFunc(parts, func(a, b fs.DirEntry) int { return strings.Compare(a.Name, b.Name) })
			for _, part := range parts {
				partAbs := filepath.Join(childAbs, part.Name)
				partRel := childRel + "/" + part.Name
				if part.Kind == fs.KindFile && isAllowedPartRemnant(childRel, part.Name) {
					size, mod, found, err := statRegularFile(root, partAbs)
					if err != nil {
						insp.damaged = true
						insp.reason = err.Error()
						return insp
					}
					if found {
						remnants = append(remnants, rosterFileEntry{rel: partRel, abs: partAbs, size: size})
						recordFile(size, mod)
					}
					continue
				}
				idx, ok := parseRosterPartFileName(part.Name)
				if part.Kind != fs.KindFile || !ok {
					insp.damaged = true
					insp.reason = "unexpected entry in parts directory: " + part.Name
					return insp
				}
				data, size, mod, found, err := readRegularFileWithMeta(root, partAbs)
				if err != nil {
					insp.damaged = true
					insp.reason = err.Error()
					return insp
				}
				if found {
					if allowHead {
						var p api.IntegrationRosterPart
						if err := validateStagedIntegrationPart(data, cand.segments, idx, insp.hasHead, head, &p); err != nil {
							insp.damaged = true
							insp.reason = err.Error()
							return insp
						}
						if !intPartsSeen {
							intPartsSeen, intPartsCount, intPartsActor, intPartsExec = true, p.Count, p.ActorExecutionID, p.ExecutionID
						} else if p.Count != intPartsCount || p.ActorExecutionID != intPartsActor || p.ExecutionID != intPartsExec {
							insp.damaged = true
							insp.reason = "inconsistent integration roster part " + part.Name
							return insp
						}
						if intPartIndices == nil {
							intPartIndices = map[uint64]bool{}
						}
						intPartIndices[idx] = true
					} else {
						var p api.PublicationRosterPart
						if err := validateStagedPublicationPart(data, cand.segments, idx, &p); err != nil {
							insp.damaged = true
							insp.reason = err.Error()
							return insp
						}
					}
					insp.parts = append(insp.parts, rosterFileEntry{rel: partRel, abs: partAbs, size: size})
					recordFile(size, mod)
				}
			}
		default:
			insp.damaged = true
			insp.reason = "unexpected " + string(entry.Kind) + " in staged roster leaf: " + entry.Name
			return insp
		}
	}
	insp.parts = append(insp.parts, remnants...)
	if allowHead && insp.hasHead {
		if uint64(len(intPartIndices)) != head.Next {
			insp.damaged = true
			insp.reason = "integration roster parts do not match head.json Next"
			return insp
		}
		for i := range head.Next {
			if !intPartIndices[i] {
				insp.damaged = true
				insp.reason = "integration roster missing committed part declared by head.json"
				return insp
			}
		}
	}
	if !hasFile {
		// A structurally valid empty leaf (for example, left after a transient
		// directory-removal failure once all files were deleted) converges by
		// directory modification time rather than staying permanently Kept.
		dirMod, err := fs.DirectoryModTime(root, cand.abs)
		if err != nil {
			insp.damaged = true
			insp.reason = err.Error()
			return insp
		}
		if insp.hasPartsDir {
			partsMod, err := fs.DirectoryModTime(root, filepath.Join(cand.abs, "parts"))
			if err != nil {
				insp.damaged = true
				insp.reason = err.Error()
				return insp
			}
			if partsMod.After(dirMod) {
				dirMod = partsMod
			}
		}
		insp.latestMod = dirMod
	}
	return insp
}

func validateStagedPublicationPart(data []byte, segments []string, idx uint64, part *api.PublicationRosterPart) error {
	if err := json.Unmarshal(data, part); err != nil {
		return errors.Join(errors.New("damaged publication roster part"), err)
	}
	if part.Digest != segments[2] || part.Count == 0 || part.Index != idx || part.Index >= part.Count {
		return errors.New("publication roster part binding mismatch")
	}
	if len(part.Members) == 0 || len(part.Members) > api.RosterPartLimit {
		return errors.New("publication roster part has invalid member count")
	}
	for _, m := range part.Members {
		if !api.ValidIdentity(m.TaskID) || m.Generation == 0 || m.Revision == 0 {
			return errors.New("publication roster part has invalid member version")
		}
	}
	return nil
}

func validateStagedIntegrationHead(data []byte, segments []string, leafGen uint64, head *integrationRosterHead) error {
	if err := json.Unmarshal(data, head); err != nil {
		return errors.Join(errors.New("damaged integration roster head"), err)
	}
	if head.Group != segments[2] ||
		!api.ValidIdentity(head.Client) || tokenHash(head.Client) != segments[3] ||
		!api.ValidIdentity(head.Actor) || !api.ValidIdentity(head.Execution) ||
		head.Generation != leafGen || head.Count == 0 || head.Next > head.Count {
		return errors.New("integration roster head binding mismatch")
	}
	return nil
}

func validateStagedIntegrationPart(data []byte, segments []string, idx uint64, hasHead bool, head integrationRosterHead, part *api.IntegrationRosterPart) error {
	if err := json.Unmarshal(data, part); err != nil {
		return errors.Join(errors.New("damaged integration roster part"), err)
	}
	if part.GroupID != segments[2] ||
		!api.ValidIdentity(part.ActorExecutionID) || !api.ValidIdentity(part.ExecutionID) ||
		part.Count == 0 || part.Index != idx || part.Index >= part.Count {
		return errors.New("integration roster part binding mismatch")
	}
	if (len(part.Members) == 0 && len(part.Edges) == 0) || len(part.Members) > api.RosterPartLimit || len(part.Edges) > api.RosterPartLimit {
		return errors.New("integration roster part has invalid size")
	}
	if hasHead && (part.Count != head.Count || part.ActorExecutionID != head.Actor || part.ExecutionID != head.Execution) {
		return errors.New("integration roster part does not match head.json")
	}
	return nil
}

func loadActivePublicationHashes(root string) (map[string]bool, error) {
	pubDir := filepath.Join(root, servicePath("publications"))
	exists, err := fs.DirectoryExists(root, pubDir)
	if err != nil || !exists {
		return map[string]bool{}, err
	}
	entries, err := fs.ListDirectory(root, pubDir)
	if err != nil {
		return nil, err
	}
	active := map[string]bool{}
	for _, entry := range entries {
		if entry.Kind != fs.KindFile || !strings.HasSuffix(entry.Name, ".json") {
			return nil, errors.New("unexpected entry in publications directory: " + entry.Name)
		}
		data, err := fs.ReadRegularFile(root, filepath.Join(pubDir, entry.Name))
		if err != nil {
			return nil, err
		}
		var pub api.Publication
		if err := json.Unmarshal(data, &pub); err != nil {
			return nil, errors.Join(errors.New("damaged publication record "+entry.Name), err)
		}
		if pub.ID == "" || entry.Name != pub.ID+".json" {
			return nil, errors.New("publication record " + entry.Name + " has mismatched ID")
		}
		switch pub.Status {
		case "prepared":
			active[tokenHash(pub.ID)] = true
		case "published":
		default:
			return nil, errors.New("publication record " + entry.Name + " has unknown status " + strconv.Quote(pub.Status))
		}
	}
	return active, nil
}

func loadIntegrationTargetBinding(root, targetID string) (activeIntegrationBinding, error) {
	var record integrationRecord
	found, err := readJSON(root, servicePath(integrationName(targetID)), &record)
	if err != nil || !found {
		return activeIntegrationBinding{}, err
	}
	switch record.Value.Phase {
	case "reserved", "pushing":
		if record.Value.ID != targetID {
			return activeIntegrationBinding{}, errors.New("integration record target mismatch")
		}
		if record.Value.Request.GroupID == "" {
			return activeIntegrationBinding{}, nil
		}
		if !api.ValidIdentity(record.Value.ClientID) || record.Value.AuthorityGeneration == 0 {
			return activeIntegrationBinding{}, errors.New("active integration record missing holder binding")
		}
		digest, err := api.IntegrationRosterDigest(record.Value.Request)
		if err != nil {
			return activeIntegrationBinding{}, err
		}
		return activeIntegrationBinding{
			active:     true,
			target:     record.Value.ID,
			digest:     digest,
			group:      record.Value.Request.GroupID,
			clientHash: tokenHash(record.Value.ClientID),
			generation: strconv.FormatUint(record.Value.AuthorityGeneration, 10),
		}, nil
	case "integrated", "released", "uncertain":
		return activeIntegrationBinding{}, nil
	default:
		return activeIntegrationBinding{}, errors.New("unknown integration phase " + strconv.Quote(record.Value.Phase))
	}
}

func removeRosterFile(root, rel, abs string) error {
	if err := rosterRemoveStep(rel); err != nil {
		return err
	}
	_, err := fs.RemoveRegularFileIfExists(root, abs)
	return err
}

func removeRosterLeafDirs(root string, cand rosterCandidate, hasPartsDir bool) error {
	if hasPartsDir {
		partsRel := cand.rel + "/parts"
		if err := rosterRemoveStep(partsRel); err != nil {
			return err
		}
		if _, err := fs.RemoveEmptyDirectoryIfExists(root, filepath.Join(cand.abs, "parts")); err != nil {
			return err
		}
	}
	if err := rosterRemoveStep(cand.rel); err != nil {
		return err
	}
	if _, err := fs.RemoveEmptyDirectoryIfExists(root, cand.abs); err != nil {
		return err
	}
	// Prune empty parent directories bottom-up, stopping strictly below the
	// staging root (publication-rosters or integration-rosters).
	stagingRoot := filepath.Clean(filepath.Join(root, servicePath(cand.rootName())))
	for cur := filepath.Dir(cand.abs); cur != stagingRoot && cur != root && cur != filepath.Dir(cur); cur = filepath.Dir(cur) {
		entries, err := fs.ListDirectoryWithLinks(root, cur)
		if err != nil || len(entries) > 0 {
			break
		}
		if _, err := fs.RemoveEmptyDirectoryIfExists(root, cur); err != nil {
			break
		}
	}
	return nil
}
