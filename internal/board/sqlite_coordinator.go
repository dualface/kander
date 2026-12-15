package board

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

func (r *ReadTx) GroupEvidenceSettled(groupID string) (bool, error) {
	res, err := r.GroupEvidenceSettlement(groupID)
	if err != nil {
		return false, err
	}
	return res.Settled, nil
}
