package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const (
	overviewPrefsFileName = "tui-projects.json"
	overviewPrefsSchema   = 1
)

type overviewSortMode string

const (
	overviewSortInFlight  overviewSortMode = "in_flight"
	overviewSortUnstarted overviewSortMode = "unstarted"
	overviewSortRecent    overviewSortMode = "recent"
	overviewSortName      overviewSortMode = "name"
)

var overviewSortModes = []overviewSortMode{
	overviewSortInFlight,
	overviewSortUnstarted,
	overviewSortRecent,
	overviewSortName,
}

var errOverviewPrefsSchemaUnsupported = errors.New("overview prefs schema unsupported")

type overviewPrefsRecord struct {
	Schema int              `json:"schema"`
	Sort   overviewSortMode `json:"sort"`
	Pinned []string         `json:"pinned"`
}

type overviewPrefs struct {
	Sort              overviewSortMode
	Pinned            []string
	UnsupportedSchema bool
}

func defaultOverviewPrefs() overviewPrefs {
	return overviewPrefs{Sort: overviewSortInFlight}
}

func isValidOverviewSortMode(mode overviewSortMode) bool {
	return slices.Contains(overviewSortModes, mode)
}

func nextOverviewSortMode(mode overviewSortMode) overviewSortMode {
	idx := slices.Index(overviewSortModes, mode)
	if idx < 0 {
		return overviewSortInFlight
	}
	return overviewSortModes[(idx+1)%len(overviewSortModes)]
}

func normalizePinnedIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (p overviewPrefs) isPinned(projectID string) bool {
	return projectID != "" && slices.Contains(p.Pinned, projectID)
}

func (p *overviewPrefs) setPinned(projectID string, pinned bool) {
	if projectID == "" {
		return
	}
	idx := slices.Index(p.Pinned, projectID)
	if pinned {
		if idx < 0 {
			p.Pinned = append(p.Pinned, projectID)
		}
		return
	}
	if idx >= 0 {
		p.Pinned = slices.Delete(p.Pinned, idx, idx+1)
	}
}

type overviewPrefsHeader struct {
	Schema int `json:"schema"`
}

func parseOverviewPrefs(data []byte) overviewPrefs {
	if len(bytes.TrimSpace(data)) == 0 {
		return defaultOverviewPrefs()
	}
	var header overviewPrefsHeader
	if err := json.Unmarshal(data, &header); err != nil {
		return defaultOverviewPrefs()
	}
	if header.Schema > overviewPrefsSchema {
		return overviewPrefs{
			Sort:              overviewSortInFlight,
			UnsupportedSchema: true,
		}
	}
	if header.Schema <= 0 {
		return defaultOverviewPrefs()
	}
	var rec overviewPrefsRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return defaultOverviewPrefs()
	}
	sortMode := rec.Sort
	if !isValidOverviewSortMode(sortMode) {
		sortMode = overviewSortInFlight
	}
	return overviewPrefs{
		Sort:   sortMode,
		Pinned: normalizePinnedIDs(rec.Pinned),
	}
}

func marshalOverviewPrefs(prefs overviewPrefs) ([]byte, error) {
	sortMode := prefs.Sort
	if !isValidOverviewSortMode(sortMode) {
		sortMode = overviewSortInFlight
	}
	pinned := normalizePinnedIDs(prefs.Pinned)
	if pinned == nil {
		pinned = []string{}
	}
	payload, err := json.Marshal(overviewPrefsRecord{
		Schema: overviewPrefsSchema,
		Sort:   sortMode,
		Pinned: pinned,
	})
	if err != nil {
		return nil, err
	}
	return append(payload, '\n'), nil
}

func defaultReadOverviewPrefs() ([]byte, bool, error) {
	home, err := config.ClientHome()
	if err != nil {
		return nil, false, err
	}
	return fs.ReadRegularFileIfExists(home, filepath.Join(home, overviewPrefsFileName))
}

func defaultWriteOverviewPrefs(data []byte) error {
	home, err := config.ClientHome()
	if err != nil {
		return err
	}
	if err := fs.EnsureInheritedDirectoryPath(home); err != nil {
		return err
	}
	return fs.WriteBytesAtomicInherited(home, filepath.Join(home, overviewPrefsFileName), data, true)
}

func (a *App) readOverviewPrefsRaw() ([]byte, bool, error) {
	if a.ReadOverviewPrefs != nil {
		return a.ReadOverviewPrefs()
	}
	return defaultReadOverviewPrefs()
}

func (a *App) writeOverviewPrefsRaw(data []byte) error {
	if a.WriteOverviewPrefs != nil {
		return a.WriteOverviewPrefs(data)
	}
	return defaultWriteOverviewPrefs(data)
}

func (a *App) loadOverviewPrefs() overviewPrefs {
	data, exists, err := a.readOverviewPrefsRaw()
	if err != nil || !exists {
		return defaultOverviewPrefs()
	}
	return parseOverviewPrefs(data)
}

func (a *App) mutateAndSaveOverviewPrefs(mutate func(*overviewPrefs)) error {
	mutate(&a.overviewPrefs)

	data, exists, readErr := a.readOverviewPrefsRaw()
	if readErr != nil {
		a.overviewPrefsDirty = true
		return readErr
	}
	base := defaultOverviewPrefs()
	if exists {
		base = parseOverviewPrefs(data)
		if base.UnsupportedSchema {
			return errOverviewPrefsSchemaUnsupported
		}
	}
	mutate(&base)
	payload, err := marshalOverviewPrefs(base)
	if err != nil {
		a.overviewPrefsDirty = true
		return err
	}
	if err := a.writeOverviewPrefsRaw(payload); err != nil {
		a.overviewPrefsDirty = true
		return err
	}
	a.overviewPrefs = base
	a.overviewPrefsDirty = false
	return nil
}
