package client

import (
	"encoding/json"
	"errors"
	"strconv"
)

// WithPolicyRevision returns the claim a review request that creates a batch
// sends with the given project policy revision. A joint publication sends its
// frozen payload in place of the request body, and the holders confirmed that
// payload without the revision: the revision is not part of the request
// identity, and the server clears it before it computes the publication and
// receipt digests. The returned copy carries the payload with its top-level
// policy_revision set, so the wire revision reaches the server without
// changing what the holders confirmed. A claim without a frozen payload, or a
// revision of zero, is returned as it is, so those request bodies stay byte
// for byte the same. The receiver is never modified: one proof may be sent
// again with a refreshed revision.
func (c *Claim) WithPolicyRevision(revision uint64) (*Claim, error) {
	if c == nil || len(c.PublicationPayload) == 0 || revision == 0 {
		return c, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(c.PublicationPayload, &fields); err != nil || fields == nil {
		return nil, errors.New("frozen publication payload is not a JSON object")
	}
	fields["policy_revision"] = json.RawMessage(strconv.FormatUint(revision, 10))
	payload, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	copied := *c
	copied.PublicationPayload = payload
	return &copied, nil
}
