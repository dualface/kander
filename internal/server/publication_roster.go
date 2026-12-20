package server

import (
	"github.com/dualface/kander/v2/api"
)

func publicationRosterDir(id, client string, binding api.PublicationRosterBinding) (string, error) {
	if !api.ValidIdentity(id) || !api.ValidIdentity(client) || !validRosterDigest(binding.Digest) || binding.Count == 0 {
		return "", apiError(api.CodeInvalidRequest, "invalid publication roster subject")
	}
	return "publication-rosters/" + tokenHash(id) + "/" + tokenHash(client) + "/" + binding.Digest, nil
}
