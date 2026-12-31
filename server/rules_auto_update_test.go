package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/server"
)

func TestEmbeddedServerDisablesRulesAutoUpdateByDefault(t *testing.T) {
	t.Parallel()
	s, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Version: "2.1.0",
	})
	testassert.NoErr(t, err)
	defer s.Close()

	req := httptest.NewRequest(http.MethodGet, api.RulesOfferRoute+"?kander_version=2.1.0", nil)
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusOK)

	var offer api.RulesOffer
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &offer))
	testassert.False(t, offer.Enabled, "embedded server must default RulesAutoUpdate to false")
	testassert.Eq(t, offer.Status, api.RulesOfferNone)
	testassert.Nil(t, offer.Package)

	statusReq := httptest.NewRequest(http.MethodGet, api.RulesStatusRoute, nil)
	statusReq.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	statusRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(statusRec, statusReq)
	testassert.Eq(t, statusRec.Code, http.StatusOK)
	var status api.RulesStatus
	testassert.NoErr(t, json.Unmarshal(statusRec.Body.Bytes(), &status))
	testassert.False(t, status.Enabled)
	testassert.True(t, status.LastCheck.IsZero(), "disabled embedded server must not run any check")
}
