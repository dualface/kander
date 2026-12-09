package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
)

// RosterPartLimit is the maximum number of members in an inline roster or a
// single uploaded part of a larger roster.
const RosterPartLimit = 256

// IntegrationRosterPart is an ordered part of a large integration request.
// The request digest binds its frozen members, containment edges and target.
// The holder generation is established separately from the request credential.
type IntegrationRosterPart struct {
	GroupID          string              `json:"group_id"`
	ActorExecutionID string              `json:"actor_execution_id"`
	ExecutionID      string              `json:"execution_id"`
	Index            uint64              `json:"index"`
	Count            uint64              `json:"count"`
	Members          []IntegrationMember `json:"members,omitempty"`
	Edges            []IntegrationEdge   `json:"edges,omitempty"`
}

// IntegrationRosterDigest identifies the complete semantic request. Refreshing
// an observation of the same revision and generation does not change the
// roster. The final claim still validates the actual ticket in its transaction.
func IntegrationRosterDigest(in IntegrationRequest) (string, error) {
	in.ObservationTicket = ""
	if len(in.Edges) == 0 {
		in.Edges = nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// CoordinatorRosterDigest binds every live review member to its observed
// revision and generation. Sorting makes the wire representation independent
// of the order in which the client and the service enumerate the cards.
func CoordinatorRosterDigest(members CoordinatorBasis) (string, error) {
	ordered := slices.Clone(members)
	slices.SortFunc(ordered, func(a, b PublicationMember) int { return strings.Compare(a.TaskID, b.TaskID) })
	body, err := json.Marshal(ordered)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// PublicationRosterBinding names the exact proposal material and ordered member versions.
type PublicationRosterBinding struct {
	Digest string `json:"digest"`
	Count  uint64 `json:"count"`
}

type PublicationRosterPart struct {
	PublicationRosterBinding
	Index   uint64              `json:"index"`
	Members []PublicationMember `json:"members"`
}

func PublicationRosterDigest(request PublicationPrepare) (string, error) {
	request.Roster = nil
	b, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
