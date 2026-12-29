//go:build (linux || darwin) && (amd64 || arm64)

package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

type interruptDownload struct{}

func (interruptDownload) RoundTrip(req *http.Request) (*http.Response, error) {
	var body string
	switch filepath.Base(req.URL.Path) {
	case "releases":
		body = `[{"tag_name":"v2.0.1","draft":false,"prerelease":false}]`
	case "checksums.txt":
		body = fmt.Sprintf("%064x  kander-%s-%s.tar.gz\n", 0, runtime.GOOS, runtime.GOARCH)
	default:
		if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
			return nil, err
		}
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	return &http.Response{Request: req, StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestUpdateInterrupt(t *testing.T) {
	if os.Getenv("KANDER_TEST_UPDATE_INTERRUPT") == "1" {
		version.Version = "2.0.0"
		http.DefaultTransport = interruptDownload{}
		os.Exit(Run([]string{"kander", "--json", "update"}))
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	testassert.NoErr(t, err)
	path := filepath.Join(home, ".local", "bin", "kander")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
	terminaltest.CopyExecutable(t, path)
	digest := func() [32]byte {
		data, err := os.ReadFile(path)
		testassert.NoErr(t, err)
		return sha256.Sum256(data)
	}
	before := digest()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-test.run=^TestUpdateInterrupt$")
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, config.EnvConfig + "=" + filepath.Join(home, "config.json"), "KANDER_TEST_UPDATE_INTERRUPT=1"}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	var result struct{ Error struct{ Code string } }
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || len(stdout) != 0 || json.Unmarshal(stderr.Bytes(), &result) != nil || result.Error.Code != "update_failed" || !strings.Contains(stderr.String(), context.Canceled.Error()) {
		t.Fatalf("interrupted update: %v stdout=%s stderr=%s", err, stdout, stderr.Bytes())
	}
	testassert.Eq(t, digest(), before)
}
