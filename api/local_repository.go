package api

import "strings"

const localRemotePrefix = "kander-local://"

// LocalRemote constructs a repository binding, or returns empty for invalid inputs.
func LocalRemote(clientID, digest string) string {
	value := localRemotePrefix + clientID + "/" + digest
	if !IsLocalRemote(value) {
		return ""
	}
	return value
}

// ParseLocalRemote accepts only a client identity and a lowercase SHA-256 digest.
// This is not a URL parser: valid client identities can contain colons.
func ParseLocalRemote(value string) (clientID, digest string, ok bool) {
	rest, found := strings.CutPrefix(value, localRemotePrefix)
	if !found {
		return "", "", false
	}
	clientID, digest, found = strings.Cut(rest, "/")
	if !found || !ValidIdentity(clientID) || len(digest) != 64 {
		return "", "", false
	}
	for _, c := range digest {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return "", "", false
		}
	}
	return clientID, digest, true
}

// IsLocalRemote reports whether value is a canonical local repository identity.
func IsLocalRemote(value string) bool { _, _, ok := ParseLocalRemote(value); return ok }
