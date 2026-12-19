package server

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/dualface/kander/v2/api"
)

type receiptScope struct {
	key          string
	holder       string
	caller       string
	callerSet    bool
	origin       eventOrigin
	clientID     string
	peerProtocol int
}

func scopeOf(r *http.Request) receiptScope {
	scope := receiptScope{
		key:          r.Header.Get(api.HeaderIdempotencyKey),
		holder:       holderDigest(holderOf(r)),
		origin:       eventOriginOf(r.Context()),
		clientID:     validClientID(r.Header.Get(api.HeaderClientID)),
		peerProtocol: peerProtocolOf(r),
	}
	if caller, ok := r.Context().Value(attributionKey{}).(callerAttribution); ok && caller.found {
		scope.caller = caller.value
		scope.callerSet = true
	}
	return scope
}

func (s receiptScope) eventActor(fallback string) string {
	if s.callerSet {
		return s.caller
	}
	if v := sanitizeFallbackActor(fallback); v != "" {
		return v
	}
	return s.clientID
}

func holderDigest(h holder) string {
	if h.token == "" && len(h.members) == 0 {
		return ""
	}
	var single, members string
	if h.token != "" {
		single = tokenHash(h.token)
	}
	if len(h.members) > 0 {
		sum := sha256.New()
		for _, id := range slices.Sorted(maps.Keys(h.members)) {
			writeLengthPrefixed(sum, id)
			writeLengthPrefixed(sum, tokenHash(h.members[id].Token))
		}
		members = hex.EncodeToString(sum.Sum(nil))
	}
	sum := sha256.New()
	writeLengthPrefixed(sum, single)
	writeLengthPrefixed(sum, members)
	return hex.EncodeToString(sum.Sum(nil))
}

const receiptScopeDomain = "receipt-scope-v1\x00"

func (s receiptScope) receipt(operation string) receiptAt {
	sum := sha256.New()
	sum.Write([]byte(receiptScopeDomain))
	for _, part := range []string{operation, s.holder, s.caller, s.key} {
		writeLengthPrefixed(sum, part)
	}
	return receiptAt{name: "receipts/" + hex.EncodeToString(sum.Sum(nil)) + ".json"}
}

func legacyReceipt(key string) receiptAt {
	sum := sha256.Sum256([]byte(key))
	return receiptAt{name: "receipts/" + hex.EncodeToString(sum[:]) + ".json"}
}

func writeLengthPrefixed(h hash.Hash, part string) {
	h.Write([]byte(strconv.Itoa(len(part)) + ":" + part))
}
