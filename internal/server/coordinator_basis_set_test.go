package server

import (
	"errors"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func TestCoordinatorAuthorityRequiresAnExactDistinctLiveSet(t *testing.T) {
	const a = "20261208-first-task"
	const b = "20261208-second-task"
	basis := holder{basis: &coordinatorBasis{members: api.CoordinatorBasis{
		{TaskID: a, Revision: 1, Generation: 1},
		{TaskID: b, Revision: 1, Generation: 1},
	}}}
	stop := errors.New("reached authoritative card reader")
	for _, tc := range []struct {
		name  string
		live  []string
		reads int
	}{
		{"missing", []string{a}, 0},
		{"duplicate", []string{a, a}, 0},
		{"unexpected", []string{a, "20261208-third-task"}, 0},
		{"exact in reverse order", []string{b, a}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			read := func(string) (board.Snapshot, error) {
				reads++
				return board.Snapshot{}, stop
			}
			_, err := new(project).coordinatorAuthority(nil, "review-plan", tc.live, basis, read, nil)
			if reads != tc.reads {
				t.Fatalf("read %d cards, want %d", reads, tc.reads)
			}
			if tc.reads == 1 {
				if !errors.Is(err, stop) {
					t.Fatalf("unexpected reader result: %v", err)
				}
				return
			}
			var failure *api.Error
			if !errors.As(err, &failure) || failure.Code != api.CodeEvidenceIncomplete {
				t.Fatalf("expected scope refusal, got %v", err)
			}
		})
	}
}
