package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command/commandtest"
)

func TestResidualThroughCLI(t *testing.T) {
	runGit, run, p := boundCardCLI(t)
	runGit("config", "--local", "user.name", "CLI Recorder")
	ctx := t.Context()
	card, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "cli-residual", Title: "Record residuals", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if card, err = p.PutDocument(ctx, "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if card, err = p.Move(ctx, "", card.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	id := card.TaskID
	run("move", id, "working", "--owner", "claude")
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	failWith := func(wantExit int, wantCode string, args ...string) {
		t.Helper()
		code, stdout, stderr := commandtest.Capture(func() int {
			return cli.Run(append([]string{"kander", "--lang", "en", "--json"}, args...))
		})
		var output struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal([]byte(stderr), &output)
		if code != wantExit || wantCode != "" && output.Error.Code != wantCode {
			t.Fatalf("kander %v: exit %d, stdout=%q, stderr=%q", args, code, stdout, stderr)
		}
	}

	records := write("record.json", `{"items":[{"category":"environment","text":"no iOS device","hint":"device batch"},{"category":"verification-gap","text":"Windows not run"}]}`)
	var recorded api.ResidualRecordResult
	if raw := run("residual", "record", id, "--file", records); json.Unmarshal([]byte(raw), &recorded) != nil ||
		len(recorded.Items) != 2 || recorded.Items[0].RecordedBy != "CLI Recorder" || recorded.Items[0].Hint != "device batch" {
		t.Fatalf("record result: %+v", recorded)
	}
	var list api.ResidualList
	if raw := run("residual", "list"); json.Unmarshal([]byte(raw), &list) != nil || len(list.Items) != 2 || list.Items[0].TaskTitle != "Record residuals" {
		t.Fatalf("list result: %+v", list)
	}
	triage := write("triage.json", `[{"item_id":"`+id+`.001","state":"batched","ref":"device-verification","evidence":"needs a device"}]`)
	var proposed api.ResidualTriageResult
	if raw := run("residual", "triage", "--file", triage, "--proposal"); json.Unmarshal([]byte(raw), &proposed) != nil ||
		len(proposed.Records) != 1 || proposed.Records[0].AuthorKind != api.ResidualAuthorAgent || proposed.Records[0].Author != "CLI Recorder" {
		t.Fatalf("proposal result: %+v", proposed)
	}
	var accepted api.ResidualTriageResult
	if raw := run("residual", "triage", "--accept-proposed", "--kind", "human", "--category", "environment"); json.Unmarshal([]byte(raw), &accepted) != nil ||
		len(accepted.Records) != 1 || accepted.Records[0].AuthorKind != api.ResidualAuthorHuman || accepted.Records[0].State != "batched" {
		t.Fatalf("accept result: %+v", accepted)
	}
	var detail api.ResidualDetail
	if raw := run("residual", "show", id+".001"); json.Unmarshal([]byte(raw), &detail) != nil ||
		len(detail.Records) != 2 || detail.Item.EffectiveState != "batched" {
		t.Fatalf("show result: %+v", detail)
	}
	if raw := run("residual", "list", "--state", "decided"); json.Unmarshal([]byte(raw), &list) != nil || len(list.Items) != 1 {
		t.Fatalf("decided list: %+v", list)
	}
	if raw := run("residual", "record", id, "--none"); json.Unmarshal([]byte(raw), &recorded) != nil || len(recorded.Items) != 0 {
		t.Fatalf("none record: %+v", recorded)
	}

	failWith(2, "", "residual", "record", id)
	failWith(2, "", "residual", "record", id, "--none", "--file", records)
	failWith(2, "", "residual", "triage", "--file", triage)
	failWith(2, "", "residual", "triage", "--file", triage, "--proposal", "--kind", "human")
	failWith(2, "", "residual", "triage", "--accept-proposed")
	failWith(2, "", "residual", "triage", "--accept-proposed", "--kind", "leader")
	failWith(2, "", "residual", "triage", "--file", triage, "--kind", "human", "--category", "environment")
	failWith(2, "", "residual", "triage", "--file", triage, "--kind", "agent")
	failWith(1, "board.residual_category_invalid", "residual", "record", id, "--file", write("bad.json", `{"items":[{"category":"review-deferred","text":"x"}]}`))
	failWith(1, "", "residual", "record", id, "--file", write("unknown.json", `{"items":[{"category":"scope","text":"x","severity":"high"}]}`))
}
