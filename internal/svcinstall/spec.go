package svcinstall

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

const markerPrefix = "kander-service: "

const (
	markerSchema         = 1
	schtasksMarkerSchema = 2
)

type marker struct {
	Schema int `json:"schema"`
	Spec
}

func encodeMarker(s Spec) (string, error) {
	return encodeMarkerWithSchema(markerSchema, s)
}

func encodeMarkerWithSchema(schema int, s Spec) (string, error) {
	data, err := json.Marshal(marker{Schema: schema, Spec: s})
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString(markerPrefix)
	for _, r := range string(data) {
		switch {
		case r == '-':
			out.WriteString("\\u002d")
		case r < 0x80:
			out.WriteRune(r)
		default:
			for _, unit := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&out, `\u%04x`, unit)
			}
		}
	}
	return out.String(), nil
}

func decodeMarker(data []byte) (marker, bool) {
	at := bytes.Index(data, []byte(markerPrefix))
	if at < 0 {
		return marker{}, false
	}
	var m marker
	if json.NewDecoder(bytes.NewReader(data[at+len(markerPrefix):])).Decode(&m) != nil || m.Schema < 1 {
		return marker{}, false
	}
	if _, ok := ParseKind(string(m.Kind)); !ok {
		return marker{}, false
	}
	return m, true
}

func sameMarker(a, b marker) bool {
	return a.Schema == b.Schema && a.Kind == b.Kind && a.Executable == b.Executable && slices.Equal(a.Args, b.Args) &&
		a.ClientHome == b.ClientHome && a.WorkDir == b.WorkDir && a.LogPath == b.LogPath
}

func environment(s Spec) [][2]string {
	env := [][2]string{{process.EnvManaged, "1"}}
	if s.ClientHome != "" {
		env = append(env, [2]string{config.EnvClientHome, s.ClientHome})
	}
	return env
}

func validate(s Spec, forbidden string) error {
	if _, ok := ParseKind(string(s.Kind)); !ok {
		return fmt.Errorf("unknown service %q", s.Kind)
	}
	values := append([]string{s.Executable, s.ClientHome, s.WorkDir, s.LogPath}, s.Args...)
	for _, value := range values {
		if strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }) || strings.ContainsAny(value, forbidden) {
			return errors.New(config.Text("service.invalid_value", value))
		}
	}
	for _, path := range []string{s.Executable, s.WorkDir, s.LogPath} {
		if !isAbs(path) {
			return errors.New(config.Text("service.invalid_value", path))
		}
	}
	if s.ClientHome != "" && !isAbs(s.ClientHome) {
		return errors.New(config.Text("service.invalid_value", s.ClientHome))
	}
	return nil
}

func isAbs(path string) bool {
	if filepath.IsAbs(path) || strings.HasPrefix(path, "/") {
		return true
	}
	return len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/')
}

func currentUserName() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return u.Username
}
