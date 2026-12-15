package hooks

import (
	"net/url"
	"strings"
)

func IsSensitiveHeaderName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	}
	for _, needle := range []string{"token", "secret", "key", "auth", "password", "credential", "signature"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func IsSensitiveEnvKey(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	for _, needle := range []string{"TOKEN", "SECRET", "KEY", "AUTH", "PASSWORD", "PASS", "CREDENTIAL", "PRIVATE"} {
		if strings.Contains(upper, needle) {
			return true
		}
	}
	return false
}

func SanitizeHeaderValue(name, raw string) string {
	if IsSensitiveHeaderName(name) {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower == "authorization" || lower == "proxy-authorization" {
			if scheme, _, hasSpace := strings.Cut(strings.TrimSpace(raw), " "); hasSpace {
				switch strings.ToLower(scheme) {
				case "bearer", "basic", "token", "digest":
					return scheme + " <redacted>"
				}
			}
		}
		return "<redacted>"
	}
	return SanitizeEnvTemplate(raw)
}

func SanitizeEnvValue(name, raw string) string {
	if IsSensitiveEnvKey(name) {
		return "<redacted>"
	}
	return SanitizeEnvTemplate(raw)
}

func SanitizeWebhookURL(raw string) string {
	sanitized := SanitizeEnvTemplate(raw)
	u, err := url.Parse(sanitized)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return sanitized
	}
	var b strings.Builder
	b.WriteString(u.Scheme)
	b.WriteString("://")
	if u.User != nil {
		b.WriteString("<redacted>@")
	}
	b.WriteString(u.Host)
	b.WriteString(u.Path)
	if u.RawQuery != "" {
		b.WriteByte('?')
		parts := strings.Split(u.RawQuery, "&")
		for i, part := range parts {
			if i > 0 {
				b.WriteByte('&')
			}
			k, _, hasEq := strings.Cut(part, "=")
			if hasEq {
				b.WriteString(k)
				b.WriteString("=<redacted>")
			} else {
				b.WriteString("<redacted>")
			}
		}
	}
	if u.Fragment != "" {
		b.WriteString("#<redacted>")
	}
	return b.String()
}

func SanitizeDefinition(def Definition) Definition {
	cloned := def.Clone()
	if cloned.Webhook != nil {
		cloned.Webhook.URL = SanitizeWebhookURL(cloned.Webhook.URL)
		for k, v := range cloned.Webhook.Headers {
			cloned.Webhook.Headers[k] = SanitizeHeaderValue(k, v)
		}
	}
	if cloned.Exec != nil {
		for k, v := range cloned.Exec.Env {
			cloned.Exec.Env[k] = SanitizeEnvValue(k, v)
		}
	}
	return cloned
}
