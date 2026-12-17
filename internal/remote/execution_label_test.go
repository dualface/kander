package remote

import (
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestExecutionLabel(t *testing.T) {
	cases := []struct {
		owner, client, status, want string
	}{
		{"agy", "c-42f1216e5b1c-center5900", api.ClaimActive, "agy@center5900"},
		{"agy", "c-42f1216e5b1c-center5900", api.ClaimLapsed, "agy@center5900"},
		{"agy", "c-42f1216e5b1c-center5900", api.ClaimLost, "agy@center5900"},
		{"agy", "c-42f1216e5b1c-center5900", api.ClaimReleased, "agy"},
		{"agy", "c-42f1216e5b1c-center5900", "", "agy"},
		{"agy", "", api.ClaimActive, "agy"},
		{"agy", "legacy-client", api.ClaimActive, "agy@legacy-client"},
		{"agy", "c-42f1216e5b1c", api.ClaimActive, "agy@c-42f1216e5b1c"},
		{"", "c-42f1216e5b1c-lab", api.ClaimActive, "@lab"},
	}
	for _, c := range cases {
		if got := ExecutionLabel(c.owner, c.client, c.status); got != c.want {
			t.Errorf("ExecutionLabel(%q, %q, %q) = %q, want %q", c.owner, c.client, c.status, got, c.want)
		}
	}
}
