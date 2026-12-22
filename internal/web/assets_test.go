package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestAssetContentTypesForFontsAndLicenses(t *testing.T) {
	handler := assetHandler{
		files: fstest.MapFS{
			"index.html":                        {Data: []byte("<!doctype html>")},
			"assets/inter-latin.woff2":          {Data: []byte("wOF2fontdata")},
			"assets/OFL-inter.txt":              {Data: []byte("SIL Open Font License")},
			"assets/jetbrains-mono-latin.woff2": {Data: []byte("wOF2monodata")},
			"assets/OFL-jetbrainsmono.txt":      {Data: []byte("SIL Open Font License")},
		},
	}

	cases := []struct {
		path string
		want string
	}{
		{"/assets/inter-latin.woff2", "font/woff2"},
		{"/assets/jetbrains-mono-latin.woff2", "font/woff2"},
		{"/assets/OFL-inter.txt", "text/plain; charset=utf-8"},
		{"/assets/OFL-jetbrainsmono.txt", "text/plain; charset=utf-8"},
	}

	for _, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", tc.path, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != tc.want {
			t.Errorf("%s Content-Type = %q, want %q", tc.path, got, tc.want)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("%s returned empty body", tc.path)
		}
	}
}

func TestEmbeddedDistServesBundledFontsAndLicenses(t *testing.T) {
	h := newHarness(t)
	h.login()
	cases := []struct {
		path string
		want string
	}{
		{"/assets/inter-latin.woff2", "font/woff2"},
		{"/assets/jetbrains-mono-latin.woff2", "font/woff2"},
		{"/assets/OFL-inter.txt", "text/plain; charset=utf-8"},
		{"/assets/OFL-jetbrainsmono.txt", "text/plain; charset=utf-8"},
	}
	for _, tc := range cases {
		response := h.do(http.MethodGet, tc.path, "", nil)
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", tc.path, response.StatusCode)
		}
		if got := response.Header.Get("Content-Type"); got != tc.want {
			t.Errorf("%s Content-Type = %q, want %q", tc.path, got, tc.want)
		}
		if len(body) == 0 {
			t.Errorf("%s returned empty body", tc.path)
		}
		if strings.HasSuffix(tc.path, ".woff2") && !strings.HasPrefix(string(body), "wOF2") {
			t.Errorf("%s does not start with wOF2 signature", tc.path)
		}
		if strings.HasSuffix(tc.path, ".txt") && !strings.Contains(string(body), "SIL OPEN FONT LICENSE") {
			t.Errorf("%s missing SIL OPEN FONT LICENSE header", tc.path)
		}
	}
}
