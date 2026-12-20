package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

const RosterPartLimit = 256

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

type PublicationRosterBinding struct {
	Digest string `json:"digest"`
	Count  uint64 `json:"count"`
}
