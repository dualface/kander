package terminal

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/probe"
)

func MatchAgentSession(ctx context.Context, agent, kind, value, reference string) (SessionMatch, string) {
	return MatchAgentSessionWith(ctx, nil, agent, kind, value, reference)
}

func MatchAgentSessionWith(ctx context.Context, lookup config.AgentLookup, agent, kind, value, reference string) (SessionMatch, string) {
	if value == "" {
		return SessionUncertain, config.Text("terminal.session_identity_missing")
	}
	switch kind {
	case "", "id":
		if value == reference {
			return SessionMatches, ""
		}
		return SessionDiffers, ""
	case "path":
		resolved, detail, ok := resolveSessionFile(ctx, lookup, agent, value)
		if !ok {
			return SessionUncertain, detail
		}
		if resolved == reference {
			return SessionMatches, ""
		}
		return SessionDiffers, ""
	default:
		return SessionUncertain, config.Text("terminal.session_identity_kind_unknown", kind, agent)
	}
}

func resolveSessionFile(ctx context.Context, lookup config.AgentLookup, agent, path string) (resolved, detail string, ok bool) {
	if err := ctx.Err(); err != nil {
		return "", probe.FailureDetail(err), false
	}
	definition, err := lookup.Agent(agent)
	if err != nil {
		return "", config.Text("terminal.session_file_agent_error", err.Error()), false
	}
	spec := definition.Session.File
	if spec == nil || spec.Format != "jsonl_header" {
		return "", config.Text("terminal.session_file_format_unknown", agent), false
	}
	unreadable := func(reason string) (string, string, bool) {
		return "", config.Text("terminal.session_file_unreadable", path, reason), false
	}
	if !filepath.IsAbs(path) {
		return unreadable(config.Text("terminal.session_file_not_absolute"))
	}
	anchor, err := sessionFileAnchor(path)
	if err != nil {
		return unreadable(err.Error())
	}
	if err := ctx.Err(); err != nil {
		return "", probe.FailureDetail(err), false
	}
	file, err := fs.OpenRegularFileIfExists(anchor, path)
	if err != nil {
		return unreadable(err.Error())
	}
	if file == nil {
		return unreadable(config.Text("terminal.session_file_missing"))
	}
	defer file.Close()
	header, detail, ok := readSessionHeaderLine(file, cmp.Or(spec.MaxBytes, config.DefaultSessionFileMaxBytes))
	if !ok {
		return "", detail, false
	}
	if err := ctx.Err(); err != nil {
		return "", probe.FailureDetail(err), false
	}
	var record map[string]any
	if err := json.Unmarshal(header, &record); err != nil {
		return "", config.Text("terminal.session_file_header_invalid", path), false
	}
	if spec.TypeField != "" {
		if typeValue, _ := record[spec.TypeField].(string); typeValue != spec.TypeValue {
			return "", config.Text("terminal.session_file_header_type", path), false
		}
	}
	id, _ := record[spec.IDField].(string)
	if id == "" {
		return "", config.Text("terminal.session_file_id_missing", path), false
	}
	return id, "", true
}

func readSessionHeaderLine(file *os.File, maxBytes int) (line []byte, detail string, ok bool) {
	buf := make([]byte, maxBytes+1)
	n, err := io.ReadFull(file, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, config.Text("terminal.session_file_unreadable", file.Name(), err.Error()), false
	}
	data := buf[:n]
	if index := bytes.IndexByte(data, '\n'); index >= 0 {
		return data[:index], "", true
	}
	if n > maxBytes {
		return nil, config.Text("terminal.session_file_header_too_long", maxBytes), false
	}
	return data, "", true
}

func sessionFileAnchor(abs string) (string, error) {
	if runtime.GOOS == "windows" {
		volume := filepath.VolumeName(abs)
		if volume == "" {
			return "", &probe.Error{Message: config.Text("terminal.session_file_not_absolute")}
		}
		return volume + `\`, nil
	}
	return string(os.PathSeparator), nil
}
