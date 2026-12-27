package board

import (
	"maps"
	"slices"
	"strings"
	"time"
)

type HandoffChainView struct {
	TaskID                string
	Role                  HandoffRole
	HeadTaskID            string
	TailTaskID            string
	IncomingTaskID        string
	OutgoingTaskID        string
	Members               []string
	IntegrationTarget     string
	ExternalPrerequisites []string
	Frozen                bool
	Freeze                *HandoffChainFreeze
}

func HandoffToFrom(text string) string {
	return strings.TrimSpace(MetadataFrom(text, FieldHandoffTo))
}

func ValidateHandoffToSyntax(taskID, value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", nil
	}
	if !taskIDRe.MatchString(trimmed) {
		return "", kanbanError("board.handoff_invalid_target", taskID, trimmed)
	}
	if trimmed == taskID {
		return "", kanbanError("board.handoff_self_loop", taskID)
	}
	return trimmed, nil
}

func rejectFrozenHandoffMutation(tx *Transaction, s Snapshot, nextText string) error {
	if tx.sqliteRead == nil {
		return nil
	}
	id := s.Entry.TaskID
	freeze, frozen, err := tx.sqliteRead.GetHandoffFreeze(id)
	if err != nil {
		return err
	}
	oldOut := HandoffToFrom(s.Text)
	nextOut, err := ValidateHandoffToSyntax(id, HandoffToFrom(nextText))
	if err != nil {
		return err
	}
	oldTarget := strings.TrimSpace(MetadataFrom(s.Text, FieldIntegrationTarget))
	nextTarget := strings.TrimSpace(MetadataFrom(nextText, FieldIntegrationTarget))
	oldGroup := TaskGroupFrom(s.Text)
	nextGroup := TaskGroupFrom(nextText)

	if nextOut != oldOut && s.Entry.State != "backlog" && s.Entry.State != "todo" {
		return kanbanError("board.handoff_frozen_edge_immutable", id, FieldHandoffTo)
	}

	if frozen {
		threat, _ := SectionBody(nextText, "THREAT_MODEL")
		if freeze.WorktreeGeneration != 0 && freeze.ContractDigest != "" && (ContractDigest(nextText) != freeze.ContractDigest || ReviewDigest([]byte(threat)) != freeze.ThreatDigest) {
			return kanbanError("board.handoff_frozen_edge_immutable", id, "contract")
		}
		if nextOut != oldOut || nextOut != freeze.OutgoingTaskID {
			return kanbanError("board.handoff_frozen_edge_immutable", id, FieldHandoffTo)
		}
		if nextTarget != oldTarget {
			return kanbanError("board.handoff_frozen_edge_immutable", id, FieldIntegrationTarget)
		}
		if nextGroup != oldGroup {
			return kanbanError("board.handoff_frozen_edge_immutable", id, FieldTaskGroup)
		}
	}

	if nextGroup != "" {
		if nextOut != "" {
			return kanbanError("board.handoff_group_forbidden", id)
		}
		in, err := tx.sqliteRead.IncomingHandoffs(id)
		if err != nil {
			return err
		}
		if len(in) > 0 {
			return kanbanError("board.handoff_group_forbidden", id)
		}
	}

	if nextOut != "" && nextOut != oldOut {
		if _, targetFrozen, err := tx.sqliteRead.GetHandoffFreeze(nextOut); err != nil {
			return err
		} else if targetFrozen {
			return kanbanError("board.handoff_target_frozen", id, nextOut)
		}
		targetRow, targetFound, err := tx.sqliteRead.GetTaskRow(nextOut)
		if err != nil {
			return err
		}
		if targetFound {
			if targetRow.Summary.TaskGroup != "" {
				return kanbanError("board.handoff_group_forbidden", nextOut)
			}
			if targetRow.Summary.State != "backlog" && targetRow.Summary.State != "todo" {
				return kanbanError("board.handoff_target_frozen", id, nextOut)
			}
		}
	}
	return nil
}

func resolveMemberTarget(text, defaultTarget string) (string, error) {
	explicit, err := IntegrationTargetOf(text)
	if err != nil {
		return "", err
	}
	if explicit != "" {
		return explicit, nil
	}
	return defaultTarget, nil
}

func InspectHandoffChain(r *ReadTx, taskID string, binding HandoffBindingFact, defaultTarget string) (HandoffChainView, error) {
	return r.NewScheduleGraph().InspectHandoffChain(taskID, binding, defaultTarget)
}

func (g *ScheduleGraph) InspectHandoffChain(taskID string, binding HandoffBindingFact, defaultTarget string) (HandoffChainView, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return HandoffChainView{}, err
	}
	if err := g.ensureLoaded(); err != nil {
		return HandoffChainView{}, err
	}
	r := g.r
	view := g.view
	entry, ok := view.Entries[id]
	if !ok {
		return HandoffChainView{}, kanbanError("board.task_does_not_exist", id)
	}
	rootText, err := view.Document(id)
	if err != nil {
		return HandoffChainView{}, err
	}
	rootOut, err := ValidateHandoffToSyntax(id, HandoffToFrom(rootText))
	if err != nil {
		return HandoffChainView{}, err
	}
	outgoing, incoming := g.outgoing, g.incoming
	temporaryEdge := rootOut != "" && outgoing[id] != rootOut
	if temporaryEdge {
		outgoing = maps.Clone(g.outgoing)
		incoming = make(map[string][]string, len(g.incoming)+1)
		for k, v := range g.incoming {
			incoming[k] = slices.Clone(v)
		}
		outgoing[id] = rootOut
		if !slices.Contains(incoming[rootOut], id) {
			incoming[rootOut] = append(incoming[rootOut], id)
			slices.Sort(incoming[rootOut])
		}
	}
	freeze, frozen, err := r.GetHandoffFreeze(id)
	if err != nil {
		return HandoffChainView{}, err
	}
	if !frozen && rootOut == "" && len(incoming[id]) == 0 {
		target, err := resolveMemberTarget(rootText, defaultTarget)
		if err != nil {
			return HandoffChainView{}, err
		}
		return HandoffChainView{
			TaskID:            id,
			Role:              HandoffRoleStandalone,
			HeadTaskID:        id,
			TailTaskID:        id,
			Members:           []string{id},
			IntegrationTarget: target,
		}, nil
	}
	if TaskGroupFrom(rootText) != "" {
		return HandoffChainView{}, kanbanError("board.handoff_group_forbidden", id)
	}

	seenBack := map[string]bool{id: true}
	head := id
	for {
		preds := incoming[head]
		if len(preds) == 0 {
			break
		}
		if len(preds) > 1 {
			return HandoffChainView{}, kanbanError("board.handoff_convergence", head, strings.Join(preds, ", "))
		}
		pred := preds[0]
		if seenBack[pred] {
			return HandoffChainView{}, kanbanError("board.handoff_cycle", pred)
		}
		if _, exists := view.Entries[pred]; !exists {
			return HandoffChainView{}, kanbanError("board.handoff_missing_target", pred, head)
		}
		seenBack[pred] = true
		head = pred
	}

	var members []string
	seenFwd := map[string]bool{}
	cur := head
	for {
		if seenFwd[cur] {
			return HandoffChainView{}, kanbanError("board.handoff_cycle", cur)
		}
		curEntry, exists := view.Entries[cur]
		if !exists {
			return HandoffChainView{}, kanbanError("board.handoff_missing_target", members[len(members)-1], cur)
		}
		if curEntry.State == "trash" || curEntry.State == "archived" {
			return HandoffChainView{}, kanbanError("board.handoff_broken_chain", cur, curEntry.State)
		}
		preds := incoming[cur]
		if len(preds) > 1 {
			return HandoffChainView{}, kanbanError("board.handoff_convergence", cur, strings.Join(preds, ", "))
		}
		curText, err := view.Document(cur)
		if err != nil {
			return HandoffChainView{}, err
		}
		if TaskGroupFrom(curText) != "" {
			return HandoffChainView{}, kanbanError("board.handoff_group_forbidden", cur)
		}
		next, err := ValidateHandoffToSyntax(cur, HandoffToFrom(curText))
		if err != nil {
			return HandoffChainView{}, err
		}
		seenFwd[cur] = true
		members = append(members, cur)
		if next == "" {
			break
		}
		if _, nextExists := view.Entries[next]; !nextExists {
			return HandoffChainView{}, kanbanError("board.handoff_missing_target", cur, next)
		}
		cur = next
	}

	tail := members[len(members)-1]
	if frozen {
		if freeze.HeadTaskID != head || freeze.TailTaskID != tail || !slices.Equal(freeze.ChainMembers, members) {
			return HandoffChainView{}, kanbanError("board.handoff_frozen_mismatch", id)
		}
		if binding.ProjectID != "" && freeze.Binding.ProjectID != "" && freeze.Binding.ProjectID != binding.ProjectID {
			return HandoffChainView{}, kanbanError("board.handoff_binding_mismatch", id)
		}
		if binding.Remote != "" && freeze.Binding.Remote != "" && freeze.Binding.Remote != binding.Remote {
			return HandoffChainView{}, kanbanError("board.handoff_binding_mismatch", id)
		}
		if binding.Mode != "" && freeze.Binding.Mode != "" && freeze.Binding.Mode != binding.Mode {
			return HandoffChainView{}, kanbanError("board.handoff_binding_mismatch", id)
		}
	}

	chainTarget := ""
	targetSet := false
	effectiveDefault := defaultTarget
	if frozen {
		chainTarget = freeze.IntegrationTarget
		effectiveDefault = freeze.IntegrationTarget
		targetSet = true
	}
	memberSet := make(map[string]bool, len(members))
	for _, m := range members {
		memberSet[m] = true
	}
	var allExternalPrereqs []string
	seenExt := map[string]bool{}
	for _, m := range members {
		mText, err := view.Document(m)
		if err != nil {
			return HandoffChainView{}, err
		}
		t, err := resolveMemberTarget(mText, effectiveDefault)
		if err != nil {
			return HandoffChainView{}, err
		}
		if !targetSet {
			chainTarget = t
			targetSet = true
		} else if t != chainTarget {
			return HandoffChainView{}, kanbanError("board.handoff_target_mismatch", m, t, chainTarget)
		}
		deps, err := g.resolveRaw(m)
		if err != nil {
			return HandoffChainView{}, err
		}
		for _, depID := range deps.ExpandedTaskIDs {
			if memberSet[depID] {
				return HandoffChainView{}, kanbanError("board.handoff_internal_prerequisite", m, depID)
			}
			if outgoing[depID] != "" {
				return HandoffChainView{}, kanbanError("board.handoff_prerequisite_not_tail", m, depID)
			}
			if !seenExt[depID] {
				seenExt[depID] = true
				allExternalPrereqs = append(allExternalPrereqs, depID)
			}
		}
	}

	var waitEdges map[string][]string
	if temporaryEdge {
		waitEdges = buildCombinedWaitEdges(view, outgoing, incoming, g.resolveWait)
	} else {
		waitEdges = g.combinedWaitEdges()
	}
	if err := checkCombinedWaitCyclesWithEdges(waitEdges, members); err != nil {
		return HandoffChainView{}, err
	}

	var inID, outID string
	if idx := slices.Index(members, id); idx >= 0 {
		if idx > 0 {
			inID = members[idx-1]
		}
		if idx+1 < len(members) {
			outID = members[idx+1]
		}
	}
	out := HandoffChainView{
		TaskID:                entry.TaskID,
		Role:                  DeriveHandoffRole(inID != "", outID != ""),
		HeadTaskID:            head,
		TailTaskID:            tail,
		IncomingTaskID:        inID,
		OutgoingTaskID:        outID,
		Members:               members,
		IntegrationTarget:     chainTarget,
		ExternalPrerequisites: allExternalPrereqs,
		Frozen:                frozen,
	}
	if frozen {
		cp := freeze
		out.Freeze = &cp
	}
	return out, nil
}

func (tx *Tx) FreezeHandoffChain(chain HandoffChainView, binding HandoffBindingFact, branchMode, executionID string, now time.Time) error {
	if chain.Role == HandoffRoleStandalone || len(chain.Members) < 2 {
		return nil
	}
	size := "small"
	threats := map[string]string{}
	digests := make(map[string]string, len(chain.Members))
	for _, id := range chain.Members {
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		digests[id] = ContractDigest(s.Text)
		threat, _ := SectionBody(s.Text, "THREAT_MODEL")
		threats[id] = ReviewDigest([]byte(threat))
		memberSize, err := TaskSize(s.Entry, s.Text)
		if err != nil {
			return err
		}
		if memberSize == "large" {
			size = "large"
		}
	}
	for i, m := range chain.Members {
		if existing, found, err := tx.GetHandoffFreeze(m); err != nil {
			return err
		} else if found {
			if existing.HeadTaskID != chain.HeadTaskID || existing.TailTaskID != chain.TailTaskID || !slices.Equal(existing.ChainMembers, chain.Members) {
				return kanbanError("board.handoff_frozen_mismatch", m)
			}
			continue
		}
		var inID, outID string
		if i > 0 {
			inID = chain.Members[i-1]
		}
		if i+1 < len(chain.Members) {
			outID = chain.Members[i+1]
		}
		f := HandoffChainFreeze{
			ContractDigest: digests[m], ThreatDigest: threats[m], ReviewSize: size,
			SchemaVersion:     1,
			TaskID:            m,
			Role:              DeriveHandoffRole(inID != "", outID != ""),
			HeadTaskID:        chain.HeadTaskID,
			TailTaskID:        chain.TailTaskID,
			IncomingTaskID:    inID,
			OutgoingTaskID:    outID,
			ChainMembers:      slices.Clone(chain.Members),
			IntegrationTarget: chain.IntegrationTarget,
			BranchMode:        branchMode,
			Binding:           binding,
			FrozenAt:          now.UTC(),
			FrozenByExecution: executionID,
		}
		if err := tx.PutHandoffFreeze(f); err != nil {
			return err
		}
	}
	return nil
}

func (tx *Tx) UpdateChainFreezeWorktree(members []string, headBaseCommit, worktreeID string) error {
	for _, m := range members {
		f, found, err := tx.GetHandoffFreeze(m)
		if err != nil || !found {
			if err != nil {
				return err
			}
			continue
		}
		if f.HeadBaseCommit != "" && headBaseCommit != "" && f.HeadBaseCommit != headBaseCommit {
			return kanbanError("board.handoff_frozen_mismatch", m)
		}
		if f.WorktreeID != "" && worktreeID != "" && f.WorktreeID != worktreeID {
			return kanbanError("board.handoff_frozen_mismatch", m)
		}
		changed := false
		if f.HeadBaseCommit == "" && headBaseCommit != "" {
			f.HeadBaseCommit = headBaseCommit
			changed = true
		}
		if f.WorktreeID == "" && worktreeID != "" {
			f.WorktreeID = worktreeID
			changed = true
		}
		if changed {
			if err := tx.PutHandoffFreeze(f); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkCombinedWaitCycles(view Board, outgoing map[string]string, incoming map[string][]string, roots []string) error {
	waitEdges := buildCombinedWaitEdges(view, outgoing, incoming, boardDependencies(view))
	return checkCombinedWaitCyclesWithEdges(waitEdges, roots)
}

func checkCombinedWaitCyclesWithEdges(waitEdges map[string][]string, roots []string) error {
	var visiting []string
	visited := map[string]bool{}
	var visit func(string) error
	visit = func(cur string) error {
		if visited[cur] {
			return nil
		}
		for i, seen := range visiting {
			if seen == cur {
				cycle := append(append([]string{}, visiting[i:]...), cur)
				return kanbanError("board.dependency_cycle", strings.Join(cycle, " -> "))
			}
		}
		visiting = append(visiting, cur)
		for _, next := range waitEdges[cur] {
			if err := visit(next); err != nil {
				return err
			}
		}
		visiting = visiting[:len(visiting)-1]
		visited[cur] = true
		return nil
	}
	for _, r := range roots {
		if err := visit(r); err != nil {
			return err
		}
	}
	return nil
}

func buildCombinedWaitEdges(view Board, outgoing map[string]string, incoming map[string][]string, resolve dependencyLookup) map[string][]string {
	edges := map[string][]string{}
	addEdge := func(from, to string) {
		if from == "" || to == "" {
			return
		}
		if !slices.Contains(edges[from], to) {
			edges[from] = append(edges[from], to)
		}
	}
	for src, dst := range outgoing {
		addEdge(dst, src)
	}
	headOf := map[string]string{}
	for id := range view.Entries {
		if outgoing[id] == "" && len(incoming[id]) == 0 {
			continue
		}
		cur := id
		seen := map[string]bool{cur: true}
		for len(incoming[cur]) == 1 {
			prev := incoming[cur][0]
			if seen[prev] {
				break
			}
			seen[prev] = true
			cur = prev
		}
		headOf[id] = cur
	}
	for id := range view.Entries {
		deps, err := resolve(id)
		if err != nil {
			continue
		}
		for _, dep := range deps.ExpandedTaskIDs {
			addEdge(id, dep)
			if head := headOf[id]; head != "" && head != id {
				addEdge(head, dep)
			}
		}
	}
	for k := range edges {
		slices.Sort(edges[k])
	}
	return edges
}

func ValidateExternalPrerequisiteTarget(r *ReadTx, ownerID, prereqID string) error {
	out, err := r.OutgoingHandoff(prereqID)
	if err != nil {
		return err
	}
	if out != "" {
		return kanbanError("board.handoff_prerequisite_not_tail", ownerID, prereqID)
	}
	if f, frozen, err := r.GetHandoffFreeze(prereqID); err != nil {
		return err
	} else if frozen && f.OutgoingTaskID != "" {
		return kanbanError("board.handoff_prerequisite_not_tail", ownerID, prereqID)
	}
	return nil
}

func handoffProblems(b Board, selected map[string]struct{}, skipStates map[string]struct{}, resolve dependencyLookup) []Problem {
	outgoing := map[string]string{}
	incoming := map[string][]string{}
	ids := make([]string, 0, len(b.Entries))
	for id := range b.Entries {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var problems []Problem
	for _, id := range ids {
		entry := b.Entries[id]
		if _, skipped := skipStates[entry.State]; skipped {
			if selected == nil {
				continue
			}
			if _, must := selected[id]; !must {
				continue
			}
		}
		text, err := b.Document(id)
		if err != nil {
			continue
		}
		rawOut := HandoffToFrom(text)
		if rawOut == "" {
			continue
		}
		next, err := ValidateHandoffToSyntax(id, rawOut)
		if err != nil {
			problems = append(problems, Problem{Path: entry.Path, Message: err.Error()})
			continue
		}
		if TaskGroupFrom(text) != "" {
			problems = append(problems, Problem{Path: entry.Path, Message: kanbanError("board.handoff_group_forbidden", id).Error()})
		}
		outgoing[id] = next
		incoming[next] = append(incoming[next], id)
		targetEntry, exists := b.Entries[next]
		if !exists {
			if entry.State != "backlog" {
				problems = append(problems, Problem{Path: entry.Path, Message: kanbanError("board.handoff_missing_target", id, next).Error()})
			}
			continue
		}
		if targetText, err := b.Document(next); err == nil && TaskGroupFrom(targetText) != "" {
			problems = append(problems, Problem{Path: entry.Path, Message: kanbanError("board.handoff_group_forbidden", next).Error()})
		}
		if entry.State != "backlog" && (targetEntry.State == "trash" || targetEntry.State == "archived") {
			problems = append(problems, Problem{Path: entry.Path, Message: kanbanError("board.handoff_broken_chain", next, targetEntry.State).Error()})
		}
	}
	if len(outgoing) == 0 {
		return problems
	}
	for dst, srcs := range incoming {
		if len(srcs) > 1 {
			slices.Sort(srcs)
			path := dst
			if e, ok := b.Entries[dst]; ok {
				path = e.Path
			}
			problems = append(problems, Problem{Path: path, Message: kanbanError("board.handoff_convergence", dst, strings.Join(srcs, ", ")).Error()})
		}
	}
	for _, id := range ids {
		entry := b.Entries[id]
		if _, skipped := skipStates[entry.State]; skipped {
			if selected == nil {
				continue
			}
			if _, must := selected[id]; !must {
				continue
			}
		}
		deps, err := resolve(id)
		if err != nil {
			continue
		}
		chainSet := chainMembersOf(id, outgoing, incoming)
		for _, dep := range deps.ExpandedTaskIDs {
			if chainSet[dep] {
				problems = append(problems, Problem{Path: entry.Path, Message: kanbanError("board.handoff_internal_prerequisite", id, dep).Error()})
			} else if outgoing[dep] != "" {
				problems = append(problems, Problem{Path: entry.Path, Message: kanbanError("board.handoff_prerequisite_not_tail", id, dep).Error()})
			}
		}
	}
	waitEdges := buildCombinedWaitEdges(b, outgoing, incoming, resolve)
	reportedCycles := map[string]bool{}
	var visiting []string
	visited := map[string]bool{}
	var visit func(string)
	visit = func(cur string) {
		if visited[cur] {
			return
		}
		for i, seen := range visiting {
			if seen == cur {
				cycle := append(append([]string{}, visiting[i:]...), cur)
				key := strings.Join(cycle, " -> ")
				if !reportedCycles[key] {
					reportedCycles[key] = true
					path := cur
					if e, ok := b.Entries[cur]; ok {
						path = e.Path
					}
					problems = append(problems, Problem{Path: path, Message: t("board.dependency_cycle", key)})
				}
				return
			}
		}
		visiting = append(visiting, cur)
		for _, next := range waitEdges[cur] {
			visit(next)
		}
		visiting = visiting[:len(visiting)-1]
		visited[cur] = true
	}
	for _, id := range ids {
		if outgoing[id] != "" || len(incoming[id]) > 0 {
			visit(id)
		}
	}
	return problems
}

func chainMembersOf(id string, outgoing map[string]string, incoming map[string][]string) map[string]bool {
	if outgoing[id] == "" && len(incoming[id]) == 0 {
		return nil
	}
	members := map[string]bool{id: true}
	cur := id
	for len(incoming[cur]) == 1 {
		prev := incoming[cur][0]
		if members[prev] {
			break
		}
		members[prev] = true
		cur = prev
	}
	cur = id
	for outgoing[cur] != "" {
		next := outgoing[cur]
		if members[next] {
			break
		}
		members[next] = true
		cur = next
	}
	return members
}
