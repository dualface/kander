package board

import "testing"

func TestCheckDispatchEvidenceShape(t *testing.T) {
	fix := &DispatchFixBinding{}
	wrap := &DispatchWrapUpBinding{}
	for _, tc := range []struct {
		kind     string
		evidence DispatchEvidence
		detail   string
	}{
		{"fix", DispatchEvidence{Fix: fix}, ""},
		{"fix", DispatchEvidence{}, "fix binding required"},
		{"fix", DispatchEvidence{Fix: fix, WrapUp: wrap}, "fix binding required"},
		{"wrap-up", DispatchEvidence{WrapUp: wrap}, ""},
		{"wrap-up", DispatchEvidence{}, "wrap-up binding required"},
		{"wrap-up", DispatchEvidence{Fix: fix, WrapUp: wrap}, "wrap-up binding required"},
		{"sync", DispatchEvidence{}, ""},
		{"sync", DispatchEvidence{Fix: fix}, "sync cannot carry fix/wrap-up evidence"},
		{"sync", DispatchEvidence{WrapUp: wrap}, "sync cannot carry fix/wrap-up evidence"},
	} {
		t.Run(tc.kind+"/"+tc.detail, func(t *testing.T) {
			err := CheckDispatchEvidenceShape(tc.kind, tc.evidence)
			if tc.detail == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if want := dispatchEvidenceError(tc.detail).Error(); err == nil || err.Error() != want {
				t.Fatalf("error %v, want %s", err, want)
			}
		})
	}
}
