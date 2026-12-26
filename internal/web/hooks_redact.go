package web

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/hooks"
)

const hookRedacted = "<redacted>"

var (
	hookBearerRe = regexp.MustCompile(`(?i)\b(bearer|basic|digest)\s+[A-Za-z0-9._~+/=\-]{4,}`)
	hookSigRe    = regexp.MustCompile(`(?i)sha256=[0-9a-f]{16,}`)
	hookURLRe    = regexp.MustCompile(`https?://[^\s"'<>]+`)
	hookEnvRefRe = regexp.MustCompile(`\$\{[^}]*\}`)
	hookEnvName  = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
)

type hookScrubber struct {
	secrets []string
}

func (s *hookScrubber) add(values ...string) {
	for _, value := range values {
		if len(value) >= 6 && !slices.Contains(s.secrets, value) {
			s.secrets = append(s.secrets, value)
		}
	}
}

func (s *hookScrubber) text(in string) string {
	if in == "" {
		return in
	}
	return s.clean(hookURLRe.ReplaceAllStringFunc(in, hooks.SanitizeWebhookURLForError))
}

func (s *hookScrubber) clean(in string) string {
	if in == "" {
		return in
	}
	out := in
	secrets := slices.Clone(s.secrets)
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	for _, secret := range secrets {
		out = strings.ReplaceAll(out, secret, hookRedacted)
	}
	out = hookEnvRefRe.ReplaceAllString(out, hookRedacted)
	out = hookBearerRe.ReplaceAllString(out, "$1 "+hookRedacted)
	out = hookSigRe.ReplaceAllString(out, "sha256="+hookRedacted)
	return out
}

func (s *hookScrubber) cleanList(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, value := range in {
		out[i] = s.clean(value)
	}
	return out
}

func (s *hookScrubber) headers(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = s.clean(hooks.SanitizeHeaderValue(k, v))
	}
	return out
}

func (s *hookScrubber) env(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = s.clean(hooks.SanitizeEnvValue(k, v))
	}
	return out
}

func (s *hookScrubber) definition(def hooks.Definition) hooks.Definition {
	out := hooks.SanitizeDefinition(def)
	if out.Webhook != nil {
		out.Webhook.Headers = s.headers(out.Webhook.Headers)
		out.Webhook.URL = s.clean(hooks.SanitizeWebhookURLForError(def.Webhook.URL))
	}
	if out.Exec != nil {
		out.Exec.Command = s.cleanList(out.Exec.Command)
		out.Exec.Env = s.env(out.Exec.Env)
	}
	return out
}

func hookEnvReferences(def hooks.Definition) map[string][]string {
	refs := map[string][]string{}
	add := func(field, raw string) {
		for _, match := range hookEnvName.FindAllStringSubmatch(raw, -1) {
			if !slices.Contains(refs[field], match[1]) {
				refs[field] = append(refs[field], match[1])
			}
		}
	}
	if def.Webhook != nil {
		add("webhook.url", def.Webhook.URL)
		for k, v := range def.Webhook.Headers {
			add("webhook.headers."+k, v)
		}
		if def.Webhook.Signing != nil && def.Webhook.Signing.SecretEnv != "" {
			refs["webhook.signing.secret_env"] = []string{def.Webhook.Signing.SecretEnv}
		}
	}
	if def.Exec != nil {
		for k, v := range def.Exec.Env {
			add("exec.env."+k, v)
		}
	}
	return refs
}

func hookSecretValues(def hooks.Definition, lookup func(string) (string, bool)) []string {
	var values []string
	seen := map[string]bool{}
	add := func(value string) {
		if value != "" {
			values = append(values, value)
		}
	}
	collect := func(name string) {
		if seen[name] || lookup == nil {
			return
		}
		seen[name] = true
		if value, ok := lookup(name); ok {
			add(value)
		}
	}
	for _, names := range hookEnvReferences(def) {
		for _, name := range names {
			collect(name)
		}
	}
	if def.Webhook != nil {
		if def.Webhook.Signing != nil && def.Webhook.Signing.SecretFile != "" && def.DefinitionDir != "" {
			if secret, err := hooks.ReadSecretFile(def.DefinitionDir, def.Webhook.Signing.SecretFile); err == nil {
				add(secret)
			}
		}
		if u, err := url.Parse(def.Webhook.URL); err == nil && u.User != nil {
			if pass, ok := u.User.Password(); ok {
				add(pass)
			}
		}
		for k, v := range def.Webhook.Headers {
			if hooks.IsSensitiveHeaderName(k) {
				add(v)
				if _, rest, ok := strings.Cut(strings.TrimSpace(v), " "); ok {
					add(strings.TrimSpace(rest))
				}
			}
		}
	}
	if def.Exec != nil {
		for k, v := range def.Exec.Env {
			if hooks.IsSensitiveEnvKey(k) {
				add(v)
			}
		}
	}
	return values
}

func containsRedactionMarker(value string) bool {
	return strings.Contains(value, hookRedacted)
}
