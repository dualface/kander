package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientrebind"
)

// RepositoryBinding contains both identities of a checkout. Local is present
// even with an origin, so adding an origin preserves an existing local binding.
type RepositoryBinding struct{ Origin, Local string }

// ResolveRepositoryBinding never edits Git configuration. In read-only mode a
// missing client home or identity produces an empty Local without creating it.
// An unsafe origin leaves Origin empty, but Local is still resolved alongside
// ErrUnsafeOrigin. Callers may ignore that error only when origin is not needed.
func ResolveRepositoryBinding(ctx context.Context, home, dir string, readOnly bool) (RepositoryBinding, error) {
	origin, err := ResolveGitRemote(ctx, dir)
	result := RepositoryBinding{Origin: origin}
	if err != nil && !errors.Is(err, ErrUnsafeOrigin) {
		return result, err
	}
	originErr := err
	done := func(err error) (RepositoryBinding, error) {
		if err == nil {
			err = originErr
		}
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := gitProcess(ctx, "-C", dir, "rev-parse", "--is-bare-repository").Output()
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return done(nil)
	}
	if strings.TrimSpace(string(out)) != "false" {
		return done(nil)
	}
	out, err = gitProcess(ctx, "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return done(err)
	}
	common, err := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	if err != nil {
		return result, err
	}
	common, err = filepath.Abs(common)
	if err != nil {
		return result, err
	}
	var id string
	params := clientrebind.Params{}
	if _, allocate := clientrebind.Step(clientrebind.Initial(params), clientrebind.Identity{ReadOnly: readOnly}, params); !allocate {
		id, err = existingClientID(home)
	} else {
		id, err = ClientID(home)
	}
	if err != nil || id == "" {
		return done(err)
	}
	result.Local = api.LocalRemote(id, repositoryPathDigest(common, runtime.GOOS))
	return done(nil)
}

func repositoryPathDigest(path, goos string) string {
	path = filepath.Clean(path)
	if goos == "windows" || goos == "darwin" {
		path = strings.ToLower(path)
	}
	digest := sha256.Sum256([]byte(path))
	return hex.EncodeToString(digest[:])
}

func localizedBindingMismatch(ctx context.Context, c *client.Client, name string, err error) error {
	if !api.IsCode(err, api.CodeProjectMismatch) {
		return err
	}
	info, readErr := c.ProjectByName(ctx, name)
	if readErr != nil || info.Remote == "" {
		return err
	}
	return bindingMismatchError(info)
}

func bindingKind(remote string) string {
	if api.IsLocalRemote(remote) {
		return "local"
	}
	if remote != "" {
		return "origin"
	}
	return ""
}

func bindingMismatchError(info api.Project) error {
	return &api.Error{Code: api.CodeProjectMismatch, Message: config.Text("remote.binding_mismatch_"+bindingKind(info.Remote), info.Name)}
}
