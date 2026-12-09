package server

import (
	"encoding/json"
	"path/filepath"
	"strconv"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
)

// A large roster is stored once per confirmed revision. The execution's
// mutable view may later advance or be replaced by a new generation.
type integrationReceiptRef struct {
	Digest      string `json:"digest"`
	TargetRef   string `json:"target_ref"`
	ExecutionID string `json:"execution_id"`
	Generation  uint64 `json:"generation"`
	Revision    uint64 `json:"revision"`
}

type memberReceiptLink struct {
	Receipt *integrationReceiptRef `json:"receipt_ref"`
}

func (r integrationReceiptRef) name() string {
	file := strconv.FormatUint(r.Generation, 10) + "-" + strconv.FormatUint(r.Revision, 10) + ".json"
	return filepath.Join("integrations", api.IntegrationID(r.TargetRef), "receipts", file)
}

func (p *project) readMemberReceipt(id string, generation uint64) (api.Integration, bool, error) {
	// Existing member records contain the full integration inline.
	var stored struct {
		api.Integration
		Receipt json.RawMessage `json:"receipt_ref"`
	}
	found, err := readJSON(p.root, taskIntegrationName(id, generation), &stored)
	if err != nil || !found || stored.Receipt == nil {
		return stored.Integration, found, err
	}
	var ref integrationReceiptRef
	if err := json.Unmarshal(stored.Receipt, &ref); err != nil || !rosterAllows(rosterassembly.ReceiptRef{
		Target: api.IntegrationTarget(ref.TargetRef), Execution: api.ValidIdentity(ref.ExecutionID),
		Revision: ref.Revision != 0, Generation: ref.Generation != 0,
	}) {
		return api.Integration{}, true, apiError(api.CodeEvidenceIncomplete, "invalid member integration receipt reference")
	}
	var value api.Integration
	present, err := readJSON(p.root, servicePath(ref.name()), &value)
	if err != nil {
		return api.Integration{}, true, err
	}
	version := rosterassembly.ReceiptVersion{
		Target:    value.ID == api.IntegrationID(ref.TargetRef) && value.Request.TargetRef == ref.TargetRef,
		Execution: value.Request.ExecutionID == ref.ExecutionID, Generation: value.Generation == ref.Generation, Revision: value.Revision == ref.Revision,
	}
	original := rosterassembly.ReceiptOriginal{Present: present, Integrated: value.Phase == "integrated", Delivery: value.Request.Purpose == "deliver",
		Member: hasReceiptMember(value.Request.Members, id, generation)}
	if !rosterAllows(version) || !rosterAllows(original) {
		return api.Integration{}, true, apiError(api.CodeEvidenceIncomplete, "member integration receipt does not match its confirmed revision")
	}
	storedDigest, err := payloadDigest(value)
	if err != nil {
		return api.Integration{}, true, err
	}
	if !rosterAllows(rosterassembly.Material{Digest: ref.Digest == storedDigest}) {
		return api.Integration{}, true, apiError(api.CodeEvidenceIncomplete, "confirmed member integration receipt content changed")
	}
	return value, true, nil
}
