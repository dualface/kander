package server

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

type retirementProject struct {
	Name string `json:"name"`
	ID   string `json:"project_id"`
	board.RetirementView
	Integrations []legacyIntegration `json:"integrations,omitempty"`
	ReadError    string              `json:"read_error,omitempty"`
}

type legacyIntegration struct {
	GroupID        string `json:"group_id"`
	ExecutionID    string `json:"execution_id"`
	Target         string `json:"target"`
	Commit         string `json:"commit"`
	Phase          string `json:"phase"`
	ObservedTarget string `json:"observed_target,omitempty"`
}

func (v *retirementProject) block(reason, task, group, ref, state string) {
	v.Blockers = append(v.Blockers, board.RetirementBlocker{Reason: reason, TaskID: task, GroupID: group, Reference: ref, State: state})
}

func (v *retirementProject) scan(r *board.ReadTx, cutover bool) error {
	var err error
	v.RetirementView, err = r.RetirementView(cutover)
	if err != nil {
		return err
	}
	if err := v.checkLeases(r, cutover); err != nil {
		return err
	}
	if err := v.checkOrders(r, cutover); err != nil {
		return err
	}
	if err := v.checkCollaboration(r, cutover); err != nil {
		return err
	}
	return v.checkIntegrations(r, cutover)
}

func (v *retirementProject) checkLeases(r *board.ReadTx, cutover bool) error {
	groups, err := r.ListGroupClaims()
	if err != nil {
		return err
	}
	for _, row := range groups {
		rec, err := groupClaimRecordFromStored(row)
		if err != nil || rec.TaskID != row.GroupID || rec.Generation != row.Generation || rec.Status != row.Status || !board.ValidTaskGroup(row.GroupID) {
			return fmt.Errorf("invalid group lease %s", row.GroupID)
		}
		if rec.Status != api.ClaimReleased && !(rec.Status == api.ClaimLost && rec.Observation != nil && rec.Observation.Status == "stopped") {
			v.block("group_lease", "", row.GroupID, rec.ExecutionID, rec.Status)
		}
	}
	claims, err := r.ListClaims()
	if err != nil {
		return err
	}
	for _, row := range claims {
		rec, err := claimRecordFromStored(row)
		group, exists := v.Groups[row.TaskID]
		if err != nil || !exists || rec.TaskID != row.TaskID || rec.Generation != row.Generation || rec.Status != row.Status {
			return fmt.Errorf("invalid task lease %s", row.TaskID)
		}
		if (cutover || group != "") && rec.Status != api.ClaimReleased {
			v.block("task_lease", row.TaskID, group, rec.ExecutionID, rec.Status)
		}
	}
	return nil
}

func (v *retirementProject) checkOrders(r *board.ReadTx, cutover bool) error {
	rows, err := r.ListStartOrders("", "")
	if err != nil {
		return err
	}
	for _, row := range rows {
		order, err := startOrderFromStored(row)
		group, exists := v.Groups[row.TaskID]
		if err != nil || !exists || order.ID != row.OrderID || order.TaskID != row.TaskID || order.State != row.Status {
			return fmt.Errorf("invalid start order %s", row.OrderID)
		}
		if (cutover || group != "") && !api.StartOrderFinal(order.State) {
			v.block("start_order", row.TaskID, group, order.ID, order.State)
		}
	}
	return nil
}

func (v *retirementProject) checkCollaboration(r *board.ReadTx, cutover bool) error {
	p := project{}
	paths, err := r.ListGroupDocuments(serviceGroup, "requests/")
	if err != nil {
		return err
	}
	for _, path := range paths {
		var req api.CollabRequest
		ok, err := p.readServiceJSON(r, path, &req)
		if err != nil || !ok || requestName(req.TaskID, req.ID) != path {
			return fmt.Errorf("invalid %s", path)
		}
		if req.Dispatch != nil && req.Status != api.RequestDone && req.Status != api.RequestRejected && req.Status != api.RequestSuperseded {
			v.block("dispatch_request", req.TaskID, v.Groups[req.TaskID], req.ID, req.Status)
		}
	}
	paths, err = r.ListGroupDocuments(serviceGroup, "publications/")
	if err != nil {
		return err
	}
	for _, path := range paths {
		var pub api.Publication
		ok, err := p.readServiceJSON(r, path, &pub)
		if err != nil || !ok || publicationName(pub.ID) != path || len(pub.Members) == 0 {
			return fmt.Errorf("invalid %s", path)
		}
		if publicationIsPublished(&pub) {
			continue
		}
		for _, m := range pub.Members {
			group, exists := v.Groups[m.TaskID]
			if !exists || !publicationIsPrepared(&pub) {
				return fmt.Errorf("invalid %s", path)
			}
			if cutover || group != "" {
				v.block("review_publication", m.TaskID, group, pub.ID, pub.Status)
			}
		}
	}
	return nil
}

func (v *retirementProject) checkIntegrations(r *board.ReadTx, cutover bool) error {
	p := project{}
	docs, err := r.ListGroupDocuments(serviceGroup, "integrations/")
	if err != nil {
		return err
	}
	current := map[string]api.Integration{}
	executions := map[string]api.Integration{}
	for _, path := range docs {
		parts := strings.Split(path, "/")
		switch {
		case len(parts) == 3 && parts[2] == "current.json":
			var rec integrationRecord
			ok, err := p.readServiceJSON(r, path, &rec)
			if err != nil || !ok || rec.Value.ID != parts[1] || rec.Value.ID != api.IntegrationID(rec.Value.Request.TargetRef) {
				return fmt.Errorf("invalid %s", path)
			}
			current[parts[1]] = rec.Value
		case len(parts) == 4 && parts[2] == "executions":
			var value api.Integration
			ok, err := p.readServiceJSON(r, path, &value)
			req := value.Request
			if err != nil || !ok || value.ID != parts[1] || value.ID != api.IntegrationID(req.TargetRef) || !api.ValidIdentity(req.ExecutionID) || req.ExecutionID+".json" != parts[3] {
				return fmt.Errorf("invalid %s", path)
			}
			executions[value.ID+"/"+req.ExecutionID] = value
			if req.GroupID != "" {
				v.Integrations = append(v.Integrations, legacyIntegration{GroupID: req.GroupID, ExecutionID: req.ExecutionID, Target: req.TargetRef, Commit: req.Commit, Phase: value.Phase, ObservedTarget: value.ObservedTarget})
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(current)) {
		value := current[id]
		req := value.Request
		if req.GroupID == "" && !cutover {
			continue
		}
		if value.Status != api.ClaimReleased || value.Phase != "integrated" && value.Phase != "released" {
			v.block("integration", "", req.GroupID, req.TargetRef, value.Phase)
		}
		execution, ok := executions[id+"/"+req.ExecutionID]
		if !ok || !reflect.DeepEqual(execution, value) {
			v.block("integration_execution", "", req.GroupID, req.ExecutionID, "inconsistent")
		}
	}
	for _, key := range slices.Sorted(maps.Keys(executions)) {
		value := executions[key]
		last, ok := current[value.ID]
		if !ok {
			return fmt.Errorf("missing integration %s/current.json", value.ID)
		}
		req := value.Request
		if _, valid := integrationPhases[value.Phase]; !valid || req.TargetRef == "" || req.GroupID != "" && !board.ValidTaskGroup(req.GroupID) {
			return fmt.Errorf("invalid integration %s", key)
		}
		if req.ExecutionID != last.Request.ExecutionID && value.Generation >= last.Generation {
			v.block("integration_execution", "", req.GroupID, req.ExecutionID, "inconsistent")
		}
	}
	return nil
}
