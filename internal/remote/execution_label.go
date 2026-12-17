package remote

import "github.com/dualface/kander/v2/api"

func ExecutionLabel(owner, claimClientID, claimStatus string) string {
	if claimClientID == "" {
		return owner
	}
	switch claimStatus {
	case api.ClaimActive, api.ClaimLapsed, api.ClaimLost:
	default:
		return owner
	}
	host := ClientHost(claimClientID)
	if host == "" {
		host = claimClientID
	}
	return owner + "@" + host
}
