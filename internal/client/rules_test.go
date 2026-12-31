package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestClientRulesEndpoints(t *testing.T) {
	t.Parallel()
	const pkgName = "kander-rules-2.0.8-r1.tar.gz"
	archive := []byte("fake-gzip-bytes")

	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == api.RulesOfferRoute:
			testassert.Eq(t, r.URL.Query().Get("kander_version"), "2.0.8")
			_ = json.NewEncoder(w).Encode(api.RulesOffer{
				Enabled: true,
				Status:  api.RulesOfferAvailable,
				Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: rulespack.SHA256Hex(archive)},
			})
		case r.Method == http.MethodGet && r.URL.Path == api.RulesPackagesRoute+"/"+pkgName:
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(archive)
		case r.Method == http.MethodGet && r.URL.Path == api.RulesPackagesRoute+"/kander-rules-2.0.8-r2.tar.gz":
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(bytes.Repeat([]byte("a"), int(rulespack.MaxArchiveSize)+1))
		case r.Method == http.MethodPost && r.URL.Path == api.HostRulesRoute:
			var req api.HostRulesReport
			testassert.NoErr(t, json.NewDecoder(r.Body).Decode(&req))
			_ = json.NewEncoder(w).Encode(api.HostRulesRecord{
				ClientID:     req.ClientID,
				Name:         req.Name,
				Package:      req.Package,
				Result:       req.Result,
				ChangedFiles: req.ChangedFiles,
			})
		case r.Method == http.MethodGet && r.URL.Path == api.RulesStatusRoute:
			_ = json.NewEncoder(w).Encode(api.RulesStatus{Enabled: true})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeRouteNotFound, Message: "route not found"})
		}
	}))
	defer hs.Close()

	c, err := New(hs.URL, "c-test")
	testassert.NoErr(t, err)
	c.Retries = 0

	offer, err := c.RulesOffer(t.Context(), "2.0.8")
	testassert.NoErr(t, err)
	testassert.True(t, offer.Enabled)
	testassert.Eq(t, offer.Status, api.RulesOfferAvailable)
	testassert.NotNil(t, offer.Package)
	testassert.Eq(t, offer.Package.Name, pkgName)

	got, err := c.DownloadRulesPackage(t.Context(), pkgName)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, got, archive)

	_, err = c.DownloadRulesPackage(t.Context(), "kander-rules-2.0.8-r2.tar.gz")
	testassert.True(t, errors.Is(err, rulespack.ErrOversized), "got %v", err)

	_, err = c.DownloadRulesPackage(t.Context(), "../evil.tar.gz")
	testassert.True(t, errors.Is(err, rulespack.ErrInvalidPackage), "got %v", err)

	rec, err := c.ReportHostRules(t.Context(), api.HostRulesReport{
		ClientID:     "c-test",
		Name:         "host-a",
		Package:      pkgName,
		Result:       api.RulesResultInstalled,
		ChangedFiles: []string{"KANDER-AGENTS.md"},
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, rec.Result, api.RulesResultInstalled)
	testassert.DeepEq(t, rec.ChangedFiles, []string{"KANDER-AGENTS.md"})

	status, err := c.RulesStatus(t.Context())
	testassert.NoErr(t, err)
	testassert.True(t, status.Enabled)
}
