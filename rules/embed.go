package rules

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
)

//go:embed *.md snippets/*.md snippets/commands/[a-z]*.md snippets/commands/INDEX.md templates/prompt templates/report templates/review leader
var content embed.FS

const (
	TemplatesDir = "templates"
	SnippetsDir  = "snippets"
	LeaderDir    = "leader"
)

type Source string

const (
	SourceInstalled Source = "installed"
	SourceEmbedded  Source = "embedded"
)

func Names() []string {
	var names []string
	err := fs.WalkDir(content, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		names = append(names, p)
		return nil
	})
	if err != nil {
		return nil
	}
	sort.Strings(names)
	return names
}

func File(name string) ([]byte, error) {
	if err := validateName(name); err != nil {
		return nil, err
	}
	data, err := content.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("rules: missing %s: %w", name, err)
	}
	return data, nil
}

func Hash(name string) (string, error) {
	data, err := File(name)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func Installed(rulesDir, name string) ([]byte, Source, error) {
	if err := validateName(name); err != nil {
		return nil, "", err
	}
	if rulesDir != "" {
		data, err := os.ReadFile(filepath.Join(rulesDir, filepath.FromSlash(name)))
		if err == nil {
			return data, SourceInstalled, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, "", fmt.Errorf("rules: read installed %s: %w", name, err)
		}
	}
	data, err := File(name)
	if err != nil {
		return nil, "", err
	}
	return data, SourceEmbedded, nil
}

func Render(rulesDir, name string, data any) (string, Source, error) {
	if !strings.HasPrefix(name, TemplatesDir+"/") {
		return "", "", fmt.Errorf("rules: %q is not a template path", name)
	}
	text, source, err := Installed(rulesDir, name)
	if err != nil {
		return "", "", err
	}
	tmpl, err := template.New(name).Option("missingkey=error").Parse(string(text))
	if err != nil {
		return "", "", fmt.Errorf("rules: parse %s: %w", name, err)
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, data); err != nil {
		return "", "", fmt.Errorf("rules: render %s: %w", name, err)
	}
	return out.String(), source, nil
}

func RenderSet(rulesDir, dir, name string, data any) (string, Source, error) {
	if !strings.HasPrefix(dir, TemplatesDir+"/") && dir != TemplatesDir {
		return "", "", fmt.Errorf("rules: %q is not a template directory", dir)
	}
	set := template.New(dir).Option("missingkey=error")
	source := SourceInstalled
	found := false
	for _, rel := range Names() {
		if !strings.HasPrefix(rel, dir+"/") {
			continue
		}
		text, fileSource, err := Installed(rulesDir, rel)
		if err != nil {
			return "", "", err
		}
		if fileSource == SourceEmbedded {
			source = SourceEmbedded
		}
		if _, err := set.New(path.Base(rel)).Parse(string(text)); err != nil {
			return "", "", fmt.Errorf("rules: parse %s: %w", rel, err)
		}
		found = true
	}
	if !found {
		return "", "", fmt.Errorf("rules: no templates below %q", dir)
	}
	var out bytes.Buffer
	if err := set.ExecuteTemplate(&out, name, data); err != nil {
		return "", "", fmt.Errorf("rules: render %s/%s: %w", dir, name, err)
	}
	return out.String(), source, nil
}

func validateName(name string) error {
	if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || path.Clean(name) != name {
		return fmt.Errorf("rules: invalid name %q", name)
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("rules: invalid name %q", name)
		}
	}
	if !strings.HasSuffix(name, ".md") {
		return fmt.Errorf("rules: not a markdown rule file: %q", name)
	}
	return nil
}
