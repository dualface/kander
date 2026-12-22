package next

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/rules"
)

func TestEveryReadTargetHasEmbeddedText(t *testing.T) {
	missingRoot := filepath.Join(t.TempDir(), "rules")
	for _, target := range AllReadTargets() {
		text, source, err := rules.Section(missingRoot, target.File, target.Section)
		testassert.NoErr(t, err, "%+v", target)
		testassert.Eq(t, source, rules.SourceEmbedded, "%+v", target)
		_, body, _ := strings.Cut(text, "\n")
		testassert.True(t, strings.TrimSpace(body) != "", "%+v has no text below its heading", target)
	}
}

func TestReadTextFollowsTheReadLine(t *testing.T) {
	plain := Result{TaskID: "20261222-sample-task", State: "working", Phase: "implement", Step: "Do it.", Read: readPtr(readReviewStages)}
	withText := plain
	withText.ReadText = "## Review Stages\n\nrule\n"

	text := formatText(plain)
	testassert.True(t, strings.HasSuffix(text, "\nRead: KANDER-REVIEW-RULES.md \"Review Stages\"\n"), "plain text output: %q", text)
	testassert.Eq(t, formatText(withText), text+"\n"+withText.ReadText)

	data, err := json.Marshal(plain)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(data), "read_text")
	data, err = json.Marshal(withText)
	testassert.NoErr(t, err)
	var decoded map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &decoded))
	testassert.Eq(t, decoded["read_text"], any(withText.ReadText))
}
