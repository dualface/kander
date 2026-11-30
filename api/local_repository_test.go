package api

import (
	"strings"
	"testing"
)

func TestLocalRemote(t *testing.T) {
	digest := strings.Repeat("a1", 32)
	for _, client := range []string{"c-host", "c:host.name_1"} {
		value := LocalRemote(client, digest)
		gotClient, gotDigest, ok := ParseLocalRemote(value)
		if !ok || gotClient != client || gotDigest != digest {
			t.Fatalf("round trip %q: %s %s %v", value, gotClient, gotDigest, ok)
		}
		if SafeGitRemote(value) {
			t.Fatalf("local identity accepted as Git remote: %s", value)
		}
	}
	valid := LocalRemote("client", digest)
	for name, value := range map[string]string{
		"uppercase": "kander-local://client/" + strings.ToUpper(digest),
		"short":     valid[:len(valid)-1], "long": valid + "0", "slash": valid + "/",
		"query": valid + "?q=1", "fragment": valid + "#a", "userinfo": "kander-local://user@client/" + digest,
		"extra segment": valid + "/x", "empty client": "kander-local:///" + digest,
		"wrong scheme": "https://client/" + digest,
	} {
		t.Run(name, func(t *testing.T) {
			if IsLocalRemote(value) {
				t.Fatalf("accepted %q", value)
			}
		})
	}
	if LocalRemote("", digest) != "" || LocalRemote("client", "bad") != "" {
		t.Fatal("constructed invalid identity")
	}
}
