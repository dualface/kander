package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// embeddedSessionSettings decodes an optional session_settings JSON object in an
// embedded agent definition while rejecting explicit null or non-object values.
type embeddedSessionSettings map[string]any

func (s *embeddedSessionSettings) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("session_settings must be a JSON object")
	}
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil {
		return fmt.Errorf("session_settings: %w", err)
	}
	*s = embeddedSessionSettings(obj)
	return nil
}

func cloneSessionSettings(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for key, value := range src {
		out[key] = cloneSessionSettingsValue(value)
	}
	return out
}

func cloneSessionSettingsValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return cloneSessionSettings(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = cloneSessionSettingsValue(item)
		}
		return out
	case []string:
		return slices.Clone(typed)
	default:
		return v
	}
}

func invalidSessionSettingsString(s string) bool {
	rest := strings.ReplaceAll(s, "{cwd}", "")
	return strings.ContainsAny(rest, "{}")
}

func validateSessionSettingsValue(v any) bool {
	switch typed := v.(type) {
	case string:
		return !invalidSessionSettingsString(typed)
	case map[string]any:
		// Keys stay literal and are neither expanded nor checked for braces.
		for _, elem := range typed {
			if !validateSessionSettingsValue(elem) {
				return false
			}
		}
		return true
	case []any:
		for _, elem := range typed {
			if !validateSessionSettingsValue(elem) {
				return false
			}
		}
		return true
	case []string:
		for _, elem := range typed {
			if invalidSessionSettingsString(elem) {
				return false
			}
		}
		return true
	default:
		return true
	}
}

func validateSessionSettings(name string, settings map[string]any) error {
	if settings == nil {
		return nil
	}
	if !validateSessionSettingsValue(settings) {
		return agentDefinitionError(name, Text("config.agent_session_settings"))
	}
	return nil
}

// TemplateUsesSessionSettings reports whether any argv element references the
// {session_settings} placeholder.
func TemplateUsesSessionSettings(template []string) bool {
	return slices.ContainsFunc(template, func(arg string) bool {
		return strings.Contains(arg, "{session_settings}")
	})
}

func argsUseSessionSettings(args *AgentArgs) bool {
	if args == nil {
		return false
	}
	return TemplateUsesSessionSettings(args.Start) || TemplateUsesSessionSettings(args.Resume)
}

// AgentSessionSettingsRequiredError returns the validation error used when an
// agent's merged definition references {session_settings} without declaring
// session_settings.
func AgentSessionSettingsRequiredError(name string) error {
	return agentDefinitionError(name, Text("config.agent_session_settings_required"))
}

// RenderSessionSettings expands {cwd} in every string value of settings (nested
// objects and arrays included, leaving object keys unchanged) and encodes the
// resulting object as JSON.
func RenderSessionSettings(settings map[string]any, cwd string) ([]byte, error) {
	if settings == nil {
		return nil, errors.New("session_settings is nil")
	}
	rendered := renderSessionSettingsObject(settings, cwd)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rendered); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderSessionSettingsObject(src map[string]any, cwd string) map[string]any {
	out := make(map[string]any, len(src))
	for key, value := range src {
		out[key] = renderSessionSettingsValue(value, cwd)
	}
	return out
}

func renderSessionSettingsValue(v any, cwd string) any {
	switch typed := v.(type) {
	case string:
		return strings.ReplaceAll(typed, "{cwd}", cwd)
	case map[string]any:
		return renderSessionSettingsObject(typed, cwd)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = renderSessionSettingsValue(item, cwd)
		}
		return out
	case []string:
		out := make([]string, len(typed))
		for i, item := range typed {
			out[i] = strings.ReplaceAll(item, "{cwd}", cwd)
		}
		return out
	default:
		return v
	}
}
