package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const (
	authTerminalSchema   = 1
	authTerminalsDir     = "auth-terminals"
	maxAuthTerminalBytes = 16 << 10
)

var (
	authTerminalEnvPattern      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	authTerminalSpacePattern    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	authTerminalLauncherPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

type AuthTerminalContext struct {
	Schema    int               `json:"schema"`
	AuthID    string            `json:"auth_id"`
	Launcher  string            `json:"launcher"`
	Env       map[string]string `json:"env,omitempty"`
	Space     string            `json:"space,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
}

func authTerminalPath(home, authID string) (string, error) {
	if home == "" || !api.ValidIdentity(authID) {
		return "", errors.New("invalid authorization terminal context identity")
	}
	return filepath.Join(home, authTerminalsDir, authID+".json"), nil
}

func validateAuthTerminalContext(ctx AuthTerminalContext) error {
	if !api.ValidIdentity(ctx.AuthID) {
		return errors.New("invalid authorization id")
	}
	if !authTerminalLauncherPattern.MatchString(ctx.Launcher) {
		return fmt.Errorf("invalid launcher %q", ctx.Launcher)
	}
	if ctx.Space != "" && !authTerminalSpacePattern.MatchString(ctx.Space) {
		return fmt.Errorf("invalid space %q", ctx.Space)
	}
	for key, value := range ctx.Env {
		if !authTerminalEnvPattern.MatchString(key) {
			return fmt.Errorf("invalid environment key %q", key)
		}
		if strings.ContainsRune(value, '\x00') {
			return fmt.Errorf("invalid environment value for %q", key)
		}
	}
	return nil
}

func SaveAuthTerminalContext(home string, ctx AuthTerminalContext) error {
	path, err := authTerminalPath(home, ctx.AuthID)
	if err != nil {
		return err
	}
	ctx.Schema = authTerminalSchema
	if ctx.CreatedAt.IsZero() {
		ctx.CreatedAt = time.Now().UTC()
	}
	if err := validateAuthTerminalContext(ctx); err != nil {
		return err
	}
	text, err := marshalJSONText(ctx, false, true)
	if err != nil {
		return err
	}
	if len(text) > maxAuthTerminalBytes {
		return fmt.Errorf("origin terminal context exceeds %d bytes", maxAuthTerminalBytes)
	}
	if err := fs.EnsurePrivateDirectory(home, filepath.Dir(path), true); err != nil {
		return err
	}
	return fs.WriteTextAtomicPrivate(home, path, text, true)
}

func LoadAuthTerminalContext(home, authID string) (AuthTerminalContext, bool) {
	var zero AuthTerminalContext
	path, err := authTerminalPath(home, authID)
	if err != nil {
		return zero, false
	}
	file, err := fs.OpenRegularFileIfExists(home, path)
	if err != nil || file == nil {
		return zero, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxAuthTerminalBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxAuthTerminalBytes || !utf8.Valid(data) {
		return zero, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var got AuthTerminalContext
	if err := decoder.Decode(&got); err != nil {
		return zero, false
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return zero, false
	}
	if got.Schema != authTerminalSchema || got.AuthID != authID || validateAuthTerminalContext(got) != nil {
		return zero, false
	}
	return got, true
}

func DeleteAuthTerminalContext(home, authID string) error {
	path, err := authTerminalPath(home, authID)
	if err != nil {
		return err
	}
	_, err = fs.RemoveRegularFileIfExists(home, path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func PruneAuthTerminalContexts(home string, now time.Time, maxAge time.Duration) error {
	if home == "" {
		return errors.New("client home is required")
	}
	var category GCCategory
	var errs []error
	collectAuthTerminals(home, now, maxAge, false, &category, func(err error) {
		errs = append(errs, err)
	})
	return errors.Join(errs...)
}

func collectAuthTerminals(home string, now time.Time, maxAge time.Duration, dryRun bool, category *GCCategory, onErr func(error)) {
	dir := filepath.Join(home, authTerminalsDir)
	entries, err := fs.ListDirectory(home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		if category != nil {
			category.keep(authTerminalsDir, err.Error())
		}
		if onErr != nil {
			onErr(err)
		}
		return
	}
	cutoff := now.Add(-maxAge)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		id := authTerminalsDir + "/" + entry.Name
		path := filepath.Join(dir, entry.Name)
		if entry.Kind != fs.KindFile {
			msg := path + ": not a regular file"
			if category != nil {
				category.keep(id, msg)
			}
			if onErr != nil {
				onErr(errors.New(msg))
			}
			continue
		}
		at, size, ok, readErr := readAuthTerminalTimestamp(home, path)
		if readErr != nil {
			if category != nil {
				category.keep(id, readErr.Error())
			}
			if onErr != nil {
				onErr(readErr)
			}
			continue
		}
		if !ok || !at.Before(cutoff) {
			continue
		}
		if !dryRun {
			if _, err := fs.RemoveRegularFileIfExists(home, path); err != nil {
				if category != nil {
					category.keep(id, config.Text("gc.client_remove_failed", err.Error()))
				}
				if onErr != nil {
					onErr(err)
				}
				continue
			}
		}
		if category != nil {
			category.add(size)
		}
	}
}

func readAuthTerminalTimestamp(home, path string) (time.Time, int64, bool, error) {
	file, err := fs.OpenRegularFileIfExists(home, path)
	if err != nil {
		return time.Time{}, 0, false, err
	}
	if file == nil {
		return time.Time{}, 0, false, nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return time.Time{}, 0, false, err
	}
	size := info.Size()
	at := info.ModTime()
	data, err := io.ReadAll(io.LimitReader(file, maxAuthTerminalBytes+1))
	if err == nil && len(data) <= maxAuthTerminalBytes {
		var record struct {
			CreatedAt time.Time `json:"created_at"`
		}
		if json.Unmarshal(data, &record) == nil && !record.CreatedAt.IsZero() {
			at = record.CreatedAt
		}
	}
	return at, size, true, nil
}
