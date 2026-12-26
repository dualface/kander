package board

func (r *ReadTx) LookupCoordinatorCheckpoint(groupID string) (CoordinatorCheckpoint, bool, error) {
	if !ValidTaskGroup(groupID) {
		return CoordinatorCheckpoint{}, false, recordConflict("group_id")
	}
	var c CoordinatorCheckpoint
	found, err := r.readGroupJSON(groupID, "checkpoint.json", &c)
	if err != nil || !found {
		return CoordinatorCheckpoint{}, found, err
	}
	if c.GroupID != groupID {
		return CoordinatorCheckpoint{}, true, recordConflict("checkpoint group mismatch")
	}
	return c, true, nil
}

func (r *ReadTx) GroupEvidenceSettled(groupID string) (bool, error) {
	res, err := r.GroupEvidenceSettlement(groupID)
	if err != nil {
		return false, err
	}
	return res.Settled, nil
}
