package api

import "testing"

func TestDispatchRequestKindMapsOnlyTheDispatchKinds(t *testing.T) {
	for _, kind := range []string{RequestFix, RequestSync, RequestWrapUp} {
		if got, err := DispatchRequestKind(kind); err != nil || got != kind {
			t.Errorf("%s: %q %v", kind, got, err)
		}
	}
	for _, kind := range []string{"stop", ""} {
		if _, err := DispatchRequestKind(kind); !IsCode(err, CodeInvalidRequest) {
			t.Errorf("%q: %v", kind, err)
		}
	}
}
