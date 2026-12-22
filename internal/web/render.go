package web

import (
	"bytes"
	"net/url"
	"regexp"
	"sync"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

var (
	markdownOnce        sync.Once
	markdownEngine      goldmark.Markdown
	markdownPolicy      *bluemonday.Policy
	issueMarkdownPolicy *bluemonday.Policy
)

func markdownSetup() {
	markdownEngine = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.TaskList, extension.Linkify))
	policy := bluemonday.UGCPolicy()
	policy.RequireNoReferrerOnLinks(true)
	policy.AllowAttrs("type").Matching(regexp.MustCompile(`^checkbox$`)).OnElements("input")
	policy.AllowAttrs("checked", "disabled").Matching(regexp.MustCompile(`^(|checked|disabled)$`)).OnElements("input")
	policy.AllowAttrs("align").Matching(regexp.MustCompile(`^(left|center|right)$`)).OnElements("th", "td")
	markdownPolicy = policy

	issuePolicy := bluemonday.UGCPolicy()
	issuePolicy.AllowURLSchemes("http", "https")
	issuePolicy.AllowURLSchemeWithCustomPolicy("mailto", func(*url.URL) bool { return false })
	issuePolicy.RequireNoReferrerOnLinks(true)
	issuePolicy.AddTargetBlankToFullyQualifiedLinks(true)
	issuePolicy.AllowAttrs("type").Matching(regexp.MustCompile(`^checkbox$`)).OnElements("input")
	issuePolicy.AllowAttrs("checked", "disabled").Matching(regexp.MustCompile(`^(|checked|disabled)$`)).OnElements("input")
	issuePolicy.AllowAttrs("align").Matching(regexp.MustCompile(`^(left|center|right)$`)).OnElements("th", "td")
	issueMarkdownPolicy = issuePolicy
}

func RenderMarkdown(source string) string {
	markdownOnce.Do(markdownSetup)
	var buffer bytes.Buffer
	if err := markdownEngine.Convert([]byte(source), &buffer); err != nil {
		return ""
	}
	return string(markdownPolicy.SanitizeBytes(buffer.Bytes()))
}

func renderSectionMarkdown(source string) string {
	markdownOnce.Do(markdownSetup)
	raw := []byte(source)
	doc := markdownEngine.Parser().Parse(text.NewReader(raw))
	var remove []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if h, ok := n.(*ast.Heading); ok && h.Level == 1 {
				remove = append(remove, n)
				return ast.WalkSkipChildren, nil
			}
		}
		return ast.WalkContinue, nil
	})
	for _, n := range remove {
		if parent := n.Parent(); parent != nil {
			parent.RemoveChild(parent, n)
		}
	}
	var buffer bytes.Buffer
	if err := markdownEngine.Renderer().Render(&buffer, raw, doc); err != nil {
		return ""
	}
	return string(markdownPolicy.SanitizeBytes(buffer.Bytes()))
}

func RenderIssueMarkdown(source string) string {
	markdownOnce.Do(markdownSetup)
	var buffer bytes.Buffer
	if err := markdownEngine.Convert([]byte(source), &buffer); err != nil {
		return ""
	}
	return string(issueMarkdownPolicy.SanitizeBytes(buffer.Bytes()))
}
