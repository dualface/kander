package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
)

func TestCoordinatorReviewDigestBindsRevisionsAndGenerations(t *testing.T) {
	w := newCoordWorld(t)
	before := w.revisions()
	proof := w.proof()
	basis := slices.Clone(proof.CoordinatorBasis)
	var digest atomic.Value
	proxy := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		r.Header.Set(api.HeaderCoordinatorBasis, digest.Load().(string))
		w.f.http.Config.Handler.ServeHTTP(rw, r)
	}))
	defer proxy.Close()
	c, err := client.New(proxy.URL, "coordinator")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(w.coordinator.ID())
	plan := w.plan("digest-plan", notApplicable(), "N/A", "N/A")
	check := func(members api.CoordinatorBasis, key string) error {
		current, err := api.CoordinatorRosterDigest(members)
		if err != nil {
			t.Fatal(err)
		}
		digest.Store(current)
		_, err = p.ReviewPlan(t.Context(), key, plan, proof)
		return err
	}
	basis[0].Revision++
	expectCode(t, check(basis, "wrong-rev"), api.CodeRevisionConflict)
	basis[0].Revision--
	basis[1].Generation++
	expectCode(t, check(basis, "wrong-gen"), api.CodeRevisionConflict)
	basis[1].Generation--
	expectCode(t, check(basis[:1], "missing"), api.CodeRevisionConflict)
	if !reflect.DeepEqual(before, w.revisions()) {
		t.Fatal("a stale basis changed the cards")
	}
	slices.Reverse(basis)
	if err := check(basis, "digest"); err != nil {
		t.Fatal(err)
	}
	for id, rev := range before {
		if w.show(id).Revision != rev+1 {
			t.Fatalf("plan was not published once on %s", id)
		}
	}
}

func TestJointPublicationRosterPersistsAndBindsMaterial(t *testing.T) {
	j := prepareJointReview(t)
	in := j.publication.PublicationPrepare
	in.ID = "paged-joint"
	digest, err := api.PublicationRosterDigest(in)
	if err != nil {
		t.Fatal(err)
	}
	binding := api.PublicationRosterBinding{Digest: digest, Count: 1}
	part := api.PublicationRosterPart{PublicationRosterBinding: binding, Members: in.Members}
	in.Members = nil
	in.Roster = &binding
	post := func(part api.PublicationRosterPart, protocol int) (int, string) {
		b, err := json.Marshal(part)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/projects/"+j.first.ID()+"/publications/"+in.ID+"/roster-parts", bytes.NewReader(b))
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(protocol))
		req.Header.Set(api.HeaderClientID, "host-a")
		req.Header.Set(api.HeaderIdempotencyKey, client.NewKey())
		rw := httptest.NewRecorder()
		j.fixture.http.Config.Handler.ServeHTTP(rw, req)
		var refusal api.Error
		if rw.Code >= 400 {
			if err := json.Unmarshal(rw.Body.Bytes(), &refusal); err != nil {
				t.Fatal(err)
			}
		}
		return rw.Code, refusal.Code
	}
	if _, code := post(part, 7); code != api.CodeProtocolIncompatible {
		t.Fatalf("old protocol: %q", code)
	}
	_, err = j.first.PreparePublication(t.Context(), in)
	expectCode(t, err, api.CodeRosterIncomplete)
	for range 2 {
		if status, code := post(part, 8); status != 200 {
			t.Fatalf("append/replay: %d %s", status, code)
		}
	}
	changed := part
	changed.Members = slices.Clone(part.Members)
	changed.Members[0].Revision++
	if _, code := post(changed, 8); code != api.CodeIdempotencyMismatch {
		t.Fatalf("different part: %q", code)
	}
	_, err = j.second.PreparePublication(t.Context(), in)
	expectCode(t, err, api.CodeRosterIncomplete)
	forged := in
	forged.Operation = "review-close"
	_, err = j.first.PreparePublication(t.Context(), forged)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	_, err = j.first.Publication(t.Context(), in.ID)
	expectCode(t, err, api.CodeNotFound)
	dir, clock := j.fixture.dir, j.fixture.clock
	j.fixture.stop()
	j.fixture = start(t, dir, clock)
	j.first, j.second = j.fixture.project("host-a"), j.fixture.project("host-b")
	value, err := j.first.PreparePublication(t.Context(), in)
	if err != nil || value.Roster != nil || !slices.Equal(value.Members, part.Members) || len(value.Approvals) != 0 {
		t.Fatalf("prepare: id=%s approvals=%d err=%v", value.ID, len(value.Approvals), err)
	}
	j.publication = value
	j.confirm(t, 0)
	j.confirm(t, 1)
	proof := &client.Claim{PublicationID: value.ID}
	if _, err = j.first.ReviewPlan(t.Context(), "publish-paged", j.plan, proof); err != nil {
		t.Fatal(err)
	}
	v, err := j.first.Publication(t.Context(), in.ID)
	if err != nil || v.Status != "published" || len(v.Approvals) != 2 {
		t.Fatalf("final publication: %s %v", v.Status, err)
	}
}
