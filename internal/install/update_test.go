package install

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func TestUpdatePackageManagers(t *testing.T) {
	setupInstallHome(t)
	old := version.Version
	version.Version = "2.0.0"
	t.Cleanup(func() { version.Version = old })
	t.Run("store", func(t *testing.T) {
		SetPackagedForTest(t, true)
		opened := 0
		u := updater{store: func() error { opened++; return nil }}
		r, err := u.run(t.Context())
		if err != nil || opened != 1 || r.Status != "store_opened" || r.Method != InstallMethodStore || r.Target != "" {
			t.Fatalf("%+v %v", r, err)
		}
		u.store = func() error { return os.ErrPermission }
		if _, err := u.run(t.Context()); !errors.Is(err, os.ErrPermission) {
			t.Fatal(err)
		}
	})
	for _, id := range []string{WingetPackageStable, WingetPackageBeta} {
		t.Run(id, func(t *testing.T) {
			root, exe := wingetFixture(t, id)
			SetWingetPackageRootsForTest(t, root)
			mockCurrentBinary(t, exe)
			u := updater{supportsRules: func() (bool, string) { return false, "" }}
			r, err := u.run(t.Context())
			if err != nil || r.Status != "manual" || r.Method != InstallMethodWinget || r.Command != "winget upgrade --id "+id+" --exact" {
				t.Fatalf("%+v %v", r, err)
			}
		})
	}
	for _, formula := range []string{BrewFormulaStable, BrewFormulaBeta} {
		t.Run(formula, func(t *testing.T) {
			prefix := t.TempDir()
			mockCurrentBinary(t, writeFakeKander(t, filepath.Join(prefix, "Cellar", formula, "2.0.0", "bin")))
			prefix, err := filepath.EvalSymlinks(prefix)
			testassert.NoErr(t, err)
			var calls []string
			u := updater{brew: func(_ context.Context, exe string, args ...string) error {
				testassert.Eq(t, exe, filepath.Join(prefix, "bin", "brew"))
				calls = append(calls, strings.Join(args, " "))
				return nil
			}, probe: func(path string) string {
				testassert.Eq(t, path, filepath.Join(prefix, "opt", formula, "bin", "kander"))
				return "2.0.1"
			}}
			r, err := u.run(t.Context())
			if err != nil || r.Status != "updated" || r.Formula != formula || r.Target != "2.0.1" || !slices.Equal(calls, []string{"update", "upgrade dualface/tap/" + formula}) {
				t.Fatalf("%+v %v %v", r, err, calls)
			}
			u.brew = func(context.Context, string, ...string) error { return os.ErrPermission }
			if _, err := u.run(t.Context()); !errors.Is(err, os.ErrPermission) {
				t.Fatal(err)
			}
		})
	}
}

type updateTransport func(*http.Request) (*http.Response, error)

func (f updateTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func updateResponse(req *http.Request, body []byte) *http.Response {
	return &http.Response{Request: req, StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}
}

func testUpdateArchive(t *testing.T, goos string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if goos == "windows" {
		z := zip.NewWriter(&buf)
		w, err := z.Create("kander.exe")
		testassert.NoErr(t, err)
		_, err = w.Write([]byte("2.0.1"))
		testassert.NoErr(t, err)
		testassert.NoErr(t, z.Close())
	} else {
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		testassert.NoErr(t, tw.WriteHeader(&tar.Header{Name: "kander", Size: 5}))
		_, err := tw.Write([]byte("2.0.1"))
		testassert.NoErr(t, err)
		if goos == "darwin" {
			testassert.NoErr(t, tw.WriteHeader(&tar.Header{Name: "Kander.app/Contents/MacOS/kander", Size: 3}))
			_, err = tw.Write([]byte("app"))
			testassert.NoErr(t, err)
		}
		testassert.NoErr(t, tw.Close())
		testassert.NoErr(t, gz.Close())
	}
	return buf.Bytes()
}

func directFixture(t *testing.T, goos, arch string) (updater, string) {
	t.Helper()
	home := setupInstallHome(t)
	path := testkit.WriteExecutable(t, filepath.Join(home, ".local", "bin"), binaryName(), "2.0.0")
	mockCurrentBinary(t, path)
	setupUpgradeCheckTest(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"v2.0.1","draft":false,"prerelease":false},{"tag_name":"v2.1.0-beta.1","draft":false,"prerelease":true}]`)
	})
	version.Version = "2.0.0"
	upgradeGOOS = func() string { return goos }
	upgradeGOARCH = func() string { return arch }
	asset := "kander-" + goos + "-" + arch + ".tar.gz"
	if goos == "windows" {
		asset = "kander-windows-" + arch + ".zip"
	}
	data := testUpdateArchive(t, goos)
	sums := fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(data), asset)
	const base = "https://github.com/dualface/kander/releases/download/v2.0.1/"
	client := newUpgradeHTTPClient(time.Second)
	client.Transport = updateTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case base + "checksums.txt":
			return updateResponse(req, sums), nil
		case base + asset:
			return updateResponse(req, data), nil
		default:
			return nil, fmt.Errorf("unexpected URL %s", req.URL)
		}
	})
	return updater{download: client, probe: func(path string) string { return testkit.ReadFile(t, path) }}, path
}

func TestUpdateDirect(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			t.Run(goos+"/"+arch, func(t *testing.T) {
				u, path := directFixture(t, goos, arch)
				r, err := u.run(t.Context())
				testassert.NoErr(t, err)
				if r.Status != "updated" || r.Method != InstallMethodDirect || r.Current != "2.0.0" || r.Target != "2.0.1" || !destIsExecutable(path) {
					t.Fatalf("%+v", r)
				}
				testassert.Eq(t, testkit.ReadFile(t, path), "2.0.1")
				version.Version = "2.0.1"
				u.download = nil
				r, err = u.run(t.Context())
				testassert.NoErr(t, err)
				testassert.Eq(t, r.Status, "up_to_date")
			})
		}
	}
}

func TestUpdateDirectRefusesUnsafeReplacement(t *testing.T) {
	for _, tc := range []string{"dev", "unknown", "conflict", "checksum", "wrong-version", "timeout", "cancel", "redirect", "changed", "write", "size"} {
		t.Run(tc, func(t *testing.T) {
			u, path := directFixture(t, "linux", "amd64")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := "2.0.0"
			switch tc {
			case "dev":
				version.Version = "dev"
			case "unknown":
				mockCurrentBinary(t, stubBinary(t))
			case "conflict":
				SetBrewKanderForTest(t, BrewKander{}, true)
			case "wrong-version":
				u.probe = func(string) string { return "2.0.0" }
			case "changed":
				want = "2.0.2"
				u.probe = func(name string) string {
					if name != path {
						testassert.NoErr(t, writeBinary(path, []byte(want)))
					}
					return testkit.ReadFile(t, name)
				}
			case "write":
				old := writeExec
				t.Cleanup(func() { writeExec = old })
				writeExec = func(string, string, []byte, bool) error { return os.ErrPermission }
			default:
				old := u.download.Transport
				u.download.Transport = updateTransport(func(req *http.Request) (*http.Response, error) {
					switch tc {
					case "timeout":
						return nil, context.DeadlineExceeded
					case "cancel":
						cancel()
						return nil, ctx.Err()
					case "redirect":
						resp := updateResponse(req, nil)
						resp.StatusCode = 302
						resp.Header = http.Header{"Location": {"https://untrusted.example/archive"}}
						return resp, nil
					case "size":
						return updateResponse(req, make([]byte, maxUpdateChecksums+1)), nil
					default:
						if strings.HasSuffix(req.URL.Path, "checksums.txt") {
							return old.RoundTrip(req)
						}
						return updateResponse(req, []byte("changed")), nil
					}
				})
				if tc == "redirect" {
					upgradeHostAllowed = isAllowedUpgradeHost
					upgradeHTTPClient = u.download
					upgradeReleaseListURL = defaultUpgradeReleaseListURL
				}
			}
			if _, err := u.run(ctx); err == nil {
				t.Fatal("update succeeded")
			}
			testassert.Eq(t, testkit.ReadFile(t, path), want)
		})
	}
}

func TestUpdateMalformedArchives(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		data := testUpdateArchive(t, goos)
		extract := extractUpdateTar
		if goos == "windows" {
			extract = extractUpdateZip
		}
		if _, err := extract(data[:len(data)-3]); err == nil {
			t.Fatal("accepted truncated " + goos + " archive")
		}
	}
	if _, err := updateChecksum([]byte(strings.Repeat("a", 64)+"  file\n"+strings.Repeat("b", 64)+"  file\n"), "file"); err == nil {
		t.Fatal("accepted ambiguous checksum")
	}
}

func TestUpdateSizeLimits(t *testing.T) {
	u, _ := directFixture(t, "linux", "amd64")
	old := u.download.Transport
	u.download.Transport = updateTransport(func(req *http.Request) (*http.Response, error) {
		resp, err := old.RoundTrip(req)
		if err == nil && strings.HasSuffix(req.URL.Path, ".tar.gz") {
			resp.ContentLength = maxUpdateArchive + 1
		}
		return resp, err
	})
	if _, err := u.run(t.Context()); err == nil {
		t.Fatal("accepted oversized archive")
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	testassert.NoErr(t, tw.WriteHeader(&tar.Header{Name: "kander", Size: maxUpdateBinary + 1}))
	testassert.NoErr(t, gz.Close())
	if _, err := extractUpdateTar(buf.Bytes()); err == nil || err.Error() != invalidUpdateArchive().Error() {
		t.Fatalf("oversized member: %v", err)
	}
}
