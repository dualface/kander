package board

import (
	"reflect"
	"slices"
	"strings"
)

func (r *ReadTx) LookupCoordinatorCheckpoint(groupID string) (CoordinatorCheckpoint, bool, error) {
	if !ValidTaskGroup(groupID) {
		return CoordinatorCheckpoint{}, false, coordinatorError("group_id")
	}
	var c CoordinatorCheckpoint
	found, err := r.readGroupJSON(groupID, "checkpoint.json", &c)
	if err != nil || !found {
		return CoordinatorCheckpoint{}, found, err
	}
	if c.GroupID != groupID {
		return CoordinatorCheckpoint{}, true, coordinatorError("checkpoint group mismatch")
	}
	return c, true, nil
}

func (r *ReadTx) ListCoordinatorCheckpoints() ([]CoordinatorCheckpoint, error) {
	groups, err := r.ListGroupIDs()
	if err != nil {
		return nil, err
	}
	var out []CoordinatorCheckpoint
	for _, g := range groups {
		if !ValidTaskGroup(g) {
			continue
		}
		c, found, err := r.LookupCoordinatorCheckpoint(g)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, c)
		}
	}
	return out, nil
}

func (tx *Tx) putCheckpointTx(c CoordinatorCheckpoint) error {
	c.Schema = checkpointSchema
	c.ContentHash = ""
	c.ContentHash = coordinatorHash(c)
	if err := tx.putGroupJSON(c.GroupID, "checkpoint.json", c); err != nil {
		return err
	}
	return tx.putGroupJSON(c.GroupID, "checkpoints/"+padSeq(c.Revision)+".json", c)
}

func (tx *Tx) ClaimCoordinator(req CoordinatorClaim) (CoordinatorCheckpoint, error) {
	if !ValidTaskGroup(req.GroupID) || strings.TrimSpace(req.Owner) == "" || strings.TrimSpace(req.Token) == "" || strings.TrimSpace(req.Basis) == "" {
		return CoordinatorCheckpoint{}, coordinatorError("claim identity")
	}
	members, err := tx.GroupMembers(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if len(members) == 0 {
		return CoordinatorCheckpoint{}, coordinatorError("empty group")
	}
	reqMembers := slices.Clone(req.Members)
	slices.Sort(reqMembers)
	reqMembers = slices.Compact(reqMembers)
	membershipOK := len(reqMembers) == 0 || slices.Equal(reqMembers, members)

	existing, found, err := tx.LookupCoordinatorCheckpoint(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	claimHash := coordinatorHash(req)
	gk := newGroupKernel(existing, found, len(members))
	same := found && existing.ClaimHash == claimHash
	tokenSame := found && existing.Authority.Token == req.Token
	nextState, ok := gk.step(gk.claim(req, same, tokenSame, len(members) > 0, membershipOK))
	if !ok {
		return CoordinatorCheckpoint{}, coordinatorError("claim conflict")
	}
	if same && found && gk.revOut(nextState.Rev) == existing.Revision && gk.epochOut(nextState.Epoch) == existing.Authority.Epoch {
		return existing, nil
	}

	next := existing
	if !found {
		next = CoordinatorCheckpoint{
			Schema:  checkpointSchema,
			GroupID: req.GroupID,
			Members: map[string]CoordinatorMember{},
		}
	}
	if next.Members == nil {
		next.Members = map[string]CoordinatorMember{}
	}
	for _, id := range members {
		s, err := tx.Snapshot(id)
		if err != nil {
			return CoordinatorCheckpoint{}, err
		}
		m := next.Members[id]
		m.Revision = s.Revision
		m.Cycle = planCycle(s)
		m.State = s.Entry.State
		next.Members[id] = m
	}
	next.Revision = gk.revOut(nextState.Rev)
	next.Authority = CoordinatorAuthority{
		Owner: req.Owner,
		Token: req.Token,
		Epoch: gk.epochOut(nextState.Epoch),
	}
	next.ClaimHash = claimHash
	next.Basis = req.Basis
	next.MemberVersion = coordinatorHash(members)
	if err := tx.putCheckpointTx(next); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	return next, nil
}

func (tx *Tx) ReconcileCoordinator(req CoordinatorReconcile) (CoordinatorCheckpoint, error) {
	if !ValidTaskGroup(req.GroupID) {
		return CoordinatorCheckpoint{}, coordinatorError("group_id")
	}
	c, found, err := tx.LookupCoordinatorCheckpoint(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	members, err := tx.GroupMembers(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	gk := newGroupKernel(c, found, len(members))
	if !found || gk.refuseAuthority(c, req) {
		return CoordinatorCheckpoint{}, coordinatorError("authority mismatch")
	}
	if gk.refuseRevision(c, req) {
		return CoordinatorCheckpoint{}, coordinatorError("revision conflict")
	}
	reqHash := coordinatorHash(req)
	if c.LastRequestHash == reqHash && req.ExpectedRevision+1 == c.Revision {
		return c, nil
	}
	next := c
	if next.Members == nil {
		next.Members = map[string]CoordinatorMember{}
	}
	changed := false
	for _, id := range members {
		s, err := tx.Snapshot(id)
		if err != nil {
			return CoordinatorCheckpoint{}, err
		}
		prev := next.Members[id]
		updated := prev
		updated.Revision = s.Revision
		updated.Cycle = planCycle(s)
		updated.State = s.Entry.State
		if obs, ok := req.Members[id]; ok {
			if obs.Revision > 0 && obs.Revision != s.Revision {
				return CoordinatorCheckpoint{}, coordinatorError("member revision mismatch: " + id)
			}
			if obs.DeliveryCommit != "" {
				updated.DeliveryCommit = obs.DeliveryCommit
			}
		}
		if !reflect.DeepEqual(prev, updated) {
			next.Members[id] = updated
			changed = true
		}
	}
	blockedAfter := len(next.BlockedMembers())
	nextState, ok := gk.step(gk.reconcile(c, req, reconcileFacts{
		membersOk:    len(members) > 0,
		membership:   true,
		recoveries:   true,
		reqFail:      false,
		changed:      changed,
		blockedAfter: blockedAfter,
	}))
	if !ok {
		return CoordinatorCheckpoint{}, coordinatorError("reconcile refused")
	}
	if !changed {
		return c, nil
	}
	next.Revision = gk.revOut(nextState.Rev)
	next.LastRequestHash = reqHash
	next.MemberVersion = coordinatorHash(members)
	if err := tx.putCheckpointTx(next); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	return next, nil
}

func (tx *Tx) RecoverCoordinator(req CoordinatorRecover) (CoordinatorCheckpoint, error) {
	if !ValidTaskGroup(req.GroupID) || strings.TrimSpace(req.Decision) == "" || strings.TrimSpace(req.Reason) == "" {
		return CoordinatorCheckpoint{}, coordinatorError("recovery input")
	}
	memberID, err := NormalizeTaskID(req.Member)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	c, found, err := tx.LookupCoordinatorCheckpoint(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if !found {
		return CoordinatorCheckpoint{}, coordinatorError("checkpoint missing")
	}
	members, err := tx.GroupMembers(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	m, known := c.Members[memberID]
	gk := newGroupKernel(c, found, len(members))
	nextState, ok := gk.step(gk.recoverEvent(req, c, known, m.Blocked != nil, true, true))
	if !ok {
		return CoordinatorCheckpoint{}, coordinatorError("recover refused")
	}
	recID, err := operationID()
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	s, err := tx.Snapshot(memberID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	rec := CoordinatorRecovery{
		Schema:             recoverySchema,
		RecoveryID:         recID,
		GroupID:            req.GroupID,
		TaskID:             memberID,
		Mode:               "confirm",
		CheckpointRevision: c.Revision,
		CoordinatorEpoch:   c.Authority.Epoch,
		Decision:           req.Decision,
		Reason:             req.Reason,
		FromState:          s.Entry.State,
		FromCycle:          m.Cycle,
		ToCycle:            planCycle(s),
		RecordedAt:         tx.nowText(),
	}
	if m.Blocked != nil {
		rec.BlockedReason = m.Blocked.Reason
	}
	m.Blocked = nil
	m.Confirmed = &CoordinatorConfirmation{RecoveryID: recID, Cycle: rec.ToCycle}
	m.Cycle = rec.ToCycle
	m.Revision = s.Revision
	m.State = s.Entry.State
	c.Members[memberID] = m
	c.Recoveries = append(c.Recoveries, rec)
	c.Revision = gk.revOut(nextState.Rev)
	if err := tx.putGroupJSON(req.GroupID, recoveryName(recID), rec); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if err := tx.putCheckpointTx(c); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	return c, nil
}

func (tx *Tx) RemoveCoordinatorMember(req CoordinatorRemoveMember) (CoordinatorCheckpoint, error) {
	if !ValidTaskGroup(req.GroupID) || strings.TrimSpace(req.Decision) == "" || strings.TrimSpace(req.Reason) == "" {
		return CoordinatorCheckpoint{}, coordinatorError("remove member input")
	}
	memberID, err := NormalizeTaskID(req.Member)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	c, found, err := tx.LookupCoordinatorCheckpoint(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if !found {
		return CoordinatorCheckpoint{}, coordinatorError("checkpoint missing")
	}
	if c.Revision != req.ExpectedRevision || c.Authority.Epoch != req.ExpectedEpoch {
		return CoordinatorCheckpoint{}, coordinatorError("checkpoint revision or epoch conflict")
	}
	if _, ok := c.Members[memberID]; !ok {
		return CoordinatorCheckpoint{}, coordinatorError("member not in checkpoint")
	}
	s, err := tx.Snapshot(memberID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if s.Entry.State != "backlog" && s.Entry.State != "todo" {
		return CoordinatorCheckpoint{}, coordinatorError("cannot remove started member")
	}
	if _, hasClaim, err := tx.GetClaim(memberID); err != nil {
		return CoordinatorCheckpoint{}, err
	} else if hasClaim {
		return CoordinatorCheckpoint{}, coordinatorError("cannot remove member with claim record")
	}
	remID, err := operationID()
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	updated, err := setMetadata(s.Text, FieldTaskGroup, "")
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if err := tx.PutDocument(memberID, "spec.md", []byte(updated)); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	rem := CoordinatorRemoval{
		Schema:             1,
		RemovalID:          remID,
		GroupID:            req.GroupID,
		TaskID:             memberID,
		CheckpointRevision: c.Revision,
		CoordinatorEpoch:   c.Authority.Epoch,
		Decision:           req.Decision,
		Reason:             req.Reason,
		FromTaskGroup:      req.GroupID,
		RecordedAt:         tx.nowText(),
	}
	delete(c.Members, memberID)
	c.Removals = append(c.Removals, rem)
	c.Revision++
	members, err := tx.GroupMembers(req.GroupID)
	if err != nil {
		return CoordinatorCheckpoint{}, err
	}
	c.MemberVersion = coordinatorHash(members)
	if err := tx.putGroupJSON(req.GroupID, removalName(remID), rem); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	if err := tx.putCheckpointTx(c); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	return c, nil
}

func (r *ReadTx) GroupEvidenceSettled(groupID string) (bool, error) {
	if !ValidTaskGroup(groupID) {
		return false, nil
	}
	members, err := r.GroupMembers(groupID)
	if err != nil || len(members) == 0 {
		return false, err
	}
	var doneIDs []string
	for _, id := range members {
		row, found, err := r.GetTaskRow(id)
		if err != nil || !found {
			return false, err
		}
		if row.Summary.State != "done" && row.Summary.State != "archived" && row.Summary.State != "trash" {
			return false, nil
		}
		if row.Summary.State == "done" {
			doneIDs = append(doneIDs, id)
		}
	}
	_, hasCheckpoint, err := r.LookupCoordinatorCheckpoint(groupID)
	if err != nil {
		return false, err
	}
	if !hasCheckpoint {
		return true, nil
	}
	for _, id := range doneIDs {
		dispatches, err := r.ListDispatches(id)
		if err != nil {
			return false, err
		}
		for _, d := range dispatches {
			if d.Input.Kind == "wrap-up" && d.State == DispatchCompleted {
				_, exists, err := r.ReadGroupDocument(groupID, "wrap-up-git/"+d.Input.ID+".json")
				if err != nil {
					return false, err
				}
				if !exists {
					return false, nil
				}
			}
		}
	}
	return true, nil
}
