package rulesource

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestIsAllowedHost(t *testing.T) {
	t.Parallel()
	allowed := []string{
		"https://api.github.com/repos/dualface/kander/releases",
		"https://github.com/dualface/kander/releases/download/v2.1.0/a.tar.gz",
		"https://objects.githubusercontent.com/file",
		"https://release-assets.githubusercontent.com/file",
		"https://API.GITHUB.COM/repos/dualface/kander/releases",
	}
	for _, raw := range allowed {
		u, err := url.Parse(raw)
		testassert.NoErr(t, err)
		testassert.True(t, IsAllowedHost(u), "expected allowed: %s", raw)
	}
	denied := []string{
		"http://api.github.com/repos/dualface/kander/releases",
		"https://evil.example.com/file",
		"https://github.com.evil.example/file",
		"file:///etc/passwd",
	}
	for _, raw := range denied {
		u, err := url.Parse(raw)
		testassert.NoErr(t, err)
		testassert.False(t, IsAllowedHost(u), "expected denied: %s", raw)
	}
	testassert.False(t, IsAllowedHost(nil))
}

func TestParseReleasesFiltersDraftsAndParsesDigests(t *testing.T) {
	t.Parallel()
	digest1 := strings.Repeat("a", 64)
	digest2 := strings.Repeat("B", 64)
	payload := `[
		{
			"tag_name": "v2.2.0",
			"draft": true,
			"prerelease": false,
			"assets": [
				{"name": "kander-rules-2.2.0-r1.tar.gz", "browser_download_url": "https://github.com/draft.tar.gz", "size": 100, "digest": "sha256:` + digest1 + `"}
			]
		},
		{
			"tag_name": "v2.1.0-rc.1",
			"draft": false,
			"prerelease": true,
			"assets": [
				{"name": "kander-linux-amd64.tar.gz", "browser_download_url": "https://github.com/bin.tar.gz", "size": 1000},
				{"name": "kander-rules-2.1.0-rc.1-r1.tar.gz", "browser_download_url": "https://github.com/rc1.tar.gz", "size": 200, "digest": "sha256:` + digest2 + `"}
			]
		},
		{
			"tag_name": "v2.0.8",
			"draft": false,
			"prerelease": false,
			"assets": [
				{"name": "kander-rules-2.0.8-r1.tar.gz", "browser_download_url": "https://github.com/r1.tar.gz", "size": 150, "digest": "sha256:` + digest1 + `"},
				{"name": "kander-rules-2.0.8-r2.tar.gz", "browser_download_url": "https://github.com/r2.tar.gz", "size": 160}
			]
		}
	]`
	assets, err := ParseReleases([]byte(payload))
	testassert.NoErr(t, err)
	testassert.Len(t, assets, 3)
	testassert.Eq(t, assets[0].Name, "kander-rules-2.1.0-rc.1-r1.tar.gz")
	testassert.Eq(t, assets[0].SHA256, strings.Repeat("b", 64))
	testassert.True(t, assets[0].Prerelease)

	testassert.Eq(t, assets[1].Name, "kander-rules-2.0.8-r2.tar.gz")
	testassert.Eq(t, assets[1].SHA256, "")
	testassert.False(t, assets[1].Prerelease)

	testassert.Eq(t, assets[2].Name, "kander-rules-2.0.8-r1.tar.gz")
	testassert.Eq(t, assets[2].SHA256, digest1)
}

func TestClientFetchReleasesETagAndDownload(t *testing.T) {
	t.Parallel()
	archive := []byte("fake-archive-bytes")
	digest := rulespack.SHA256Hex(archive)
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			if r.Header.Get("If-None-Match") == `"etag-1"` {
				w.Header().Set("ETag", `"etag-1"`)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"etag-1"`)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"tag_name":"v2.1.0","draft":false,"prerelease":false,"assets":[{"name":"kander-rules-2.1.0-r1.tar.gz","browser_download_url":"` + srvURL + `/download","size":18,"digest":"sha256:` + digest + `"}]}]`))
		case "/download":
			_, _ = w.Write(archive)
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("x", 64)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	allowLocal := func(u *url.URL) bool { return u != nil && u.Host == strings.TrimPrefix(srv.URL, "http://") }
	c := &Client{
		ReleaseListURL:  srv.URL + "/releases",
		ListClient:      NewHTTPClient(DefaultListTimeout, allowLocal),
		DownloadClient:  NewHTTPClient(DefaultDownloadTimeout, allowLocal),
		HostAllowed:     allowLocal,
		MaxPackageBytes: 32,
	}

	res, err := c.FetchReleases(t.Context(), "")
	testassert.NoErr(t, err)
	testassert.False(t, res.NotModified)
	testassert.Eq(t, res.ETag, `"etag-1"`)
	testassert.Len(t, res.Assets, 1)

	res304, err := c.FetchReleases(t.Context(), res.ETag)
	testassert.NoErr(t, err)
	testassert.True(t, res304.NotModified)
	testassert.Eq(t, res304.ETag, `"etag-1"`)

	got, err := c.DownloadAsset(t.Context(), res.Assets[0])
	testassert.NoErr(t, err)
	testassert.Eq(t, string(got), string(archive))

	_, err = c.DownloadAsset(t.Context(), Asset{Name: "big.tar.gz", DownloadURL: srv.URL + "/big"})
	testassert.True(t, errors.Is(err, ErrOversized), "expected ErrOversized, got %v", err)

	_, err = (&Client{ReleaseListURL: "http://evil.example.com/releases"}).FetchReleases(t.Context(), "")
	testassert.True(t, errors.Is(err, ErrUntrustedHost), "expected ErrUntrustedHost, got %v", err)
}
