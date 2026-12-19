package server

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/i18n"
)

func (p *project) pendingFinish(tx *board.Tx, f board.HandoffChainFreeze, c board.HandoffCompletion) error {
	body, err := reportBody(&tx.ReadTx, c)
	if err != nil {
		return err
	}
	if err := tx.PutHandoffReport(c.Review.Tail, body); err != nil {
		return err
	}
	pending := api.HandoffFinish{UpdatedAt: c.CompletedAt, State: "pending", Worktree: "retained", Branch: "retained", Evidence: "retained"}
	for _, card := range c.Review.Cards[:len(c.Review.Cards)-1] {
		rec := card.Record
		pending.Dismissals = append(pending.Dismissals, api.HandoffDismissal{TaskID: card.TaskID, Generation: rec.FromGeneration, ExecutionID: rec.FromExecutionID, Result: "unconfirmed"})
	}
	if err := renderFinish(body, c.Review.Tail, &pending); err != nil {
		return err
	}
	if err := tx.PutHandoffFinish(c.Review.Tail, pending); err != nil {
		return err
	}
	return p.finishEvents(tx, f, pending, receiptScope{origin: serverEventOrigin, clientID: f.WorktreeClientID})
}

func handoffReport(r *board.ReadTx, c board.HandoffCompletion, out *api.HandoffFinish) error {
	body, ok, err := r.HandoffReport(c.Review.Tail)
	if err != nil {
		return err
	}
	if !ok {
		body, err = reportBody(r, c)
		if err != nil {
			return err
		}
	}
	return renderFinish(body, c.Review.Tail, out)
}

func elapsed(label func(string) string, start, end time.Time) string {
	if start.IsZero() || end.Before(start) {
		return label("unknown")
	}
	return end.Sub(start).Round(time.Millisecond).String()
}

func renderFinish(body board.HandoffReport, tail string, out *api.HandoffFinish) error {
	var b strings.Builder
	b.WriteString(body.Body)
	label, err := reportLabels(body)
	if err != nil {
		return err
	}
	safe := 0
	fmt.Fprintf(&b, "\n## %s\n", label("dismiss"))
	for _, d := range out.Dismissals {
		if d.Safe() {
			safe++
		}
		fmt.Fprintf(&b, "- %s · g%d · %s\n", d.TaskID, d.Generation, label(d.Result))
	}
	fmt.Fprintf(&b, "\n## %s · %s\n", label("cleanup"), label(out.State))
	fmt.Fprintf(&b, "- %s · %s\n- %s · %s\n- %s · %s\n", label("worktree"), label(out.Worktree), label("branch"), label(out.Branch), label("evidence"), label(out.Evidence))
	if out.State != "complete" {
		fmt.Fprintf(&b, "- %s %s `kander start recover %s`\n", out.Reason, label("recover"), tail)
	}
	fmt.Fprintf(&b, "\n%s · %s (%s)\n", label("total"), elapsed(label, body.StartedAt, out.UpdatedAt), out.UpdatedAt.UTC().Format(time.RFC3339))
	out.Report = b.String()
	out.Summary = fmt.Sprintf("%s · %s %d/%d · %s %s · %s %s", body.Delivery, label("dismiss"), safe, len(out.Dismissals), label("cleanup"), label(out.State), label("total"), elapsed(label, body.StartedAt, out.UpdatedAt))
	if out.Reason != "" {
		out.Summary += " · " + out.Reason + " · kander start recover " + tail
	}
	return nil
}

func reportBody(r *board.ReadTx, c board.HandoffCompletion) (body board.HandoffReport, err error) {
	h := c.Review
	tail, err := r.Snapshot(h.Tail)
	if err != nil {
		return body, err
	}
	body.Language = board.MetadataFrom(tail.Text, board.FieldLanguage)
	body.Labels = c.Results.ReportLabels
	label, err := reportLabels(body)
	if err != nil {
		return body, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s · %s\n\n%s · %s @ %s\n", label("report"), h.Tail, label("target"), h.Target, h.Base)
	if c.Confirmation.Integration == "" {
		body.Delivery = label("unchanged") + " · " + h.Target + " @ " + h.Base
		fmt.Fprintln(&b, label("unchanged"))
	} else {
		body.Delivery = fmt.Sprintf("%s · %s → %s @ %s", label("delivery"), c.Confirmation.Head, h.Target, c.Confirmation.ObservedTarget)
		fmt.Fprintf(&b, "%s · %s → %s (%s)\n", label("delivery"), c.Confirmation.Head, c.Confirmation.ObservedTarget, c.Confirmation.Integration)
	}
	for i, card := range h.Cards {
		snap, err := r.Snapshot(card.TaskID)
		if err != nil {
			return body, err
		}
		f, _, err := r.GetHandoffFreeze(card.TaskID)
		if err != nil {
			return body, err
		}
		start, end := f.StartedAt, c.CompletedAt
		if i == 0 {
			start = f.FrozenAt
			body.StartedAt = start
		}
		note, _ := board.SectionBody(snap.Text, "IMPLEMENTATION")
		if rec := card.Record; rec != nil {
			end = rec.RecordedAt
			note = cmp.Or(note, rec.Stage.Interfaces)
		} else {
			summary, _ := board.SectionBody(snap.Text, "SUMMARY")
			report, _, err := r.ReadDocument(h.Tail, "report.md")
			if err != nil {
				return body, err
			}
			note = strings.TrimSpace(note + "\n" + cmp.Or(string(report), summary))
		}
		fmt.Fprintf(&b, "\n## %d. %s (%s)\n\n%s · %s · %s\n\n%s\n", i+1, board.TitleFrom(snap.Text), card.TaskID, board.MetadataFrom(snap.Text, board.FieldOwner), elapsed(label, start, end), label("implementation"), cmp.Or(note, label("unknown")))
		if rec := card.Record; rec != nil {
			fmt.Fprintf(&b, "\n%s · %s · %s\n%s · %s\n", label("stage"), rec.HandoffCommit, rec.Stage.Acceptance, label("risks"), rec.Stage.KnownIssues)
		}
		a := c.Results.Cards[i]
		fmt.Fprintf(&b, "\n%s\n", label("acceptance"))
		var criteria []string
		for line := range strings.SplitSeq(card.Contract[board.SectionAcceptanceCriteria], "\n") {
			if text, ok := strings.CutPrefix(strings.TrimSpace(line), "- [ ]"); ok {
				criteria = append(criteria, strings.TrimSpace(text))
			}
		}
		for j, criterion := range a.Criteria {
			name := fmt.Sprint(j + 1)
			if len(criteria) == len(a.Criteria) {
				name = criteria[j]
			}
			fmt.Fprintf(&b, "- [x] %s · %s\n", name, criterion.Evidence)
		}
		fmt.Fprintf(&b, "\n%s · %s\n%s · %s\n", label("tests"), a.Verification, label("risks"), a.Risks)
	}
	plan, err := r.ReadReviewPlan(c.Confirmation.PlanID)
	if err != nil {
		return body, err
	}
	var runs strings.Builder
	rounds := 0
	for _, batch := range plan.Batches {
		view, err := r.ReadReviewBatchView(batch.BatchID)
		if err != nil {
			return body, err
		}
		fmt.Fprintf(&runs, "- %s · PMQA %s · Security %s\n", batch.BatchID, batch.Requirements["PMQA"], batch.Requirements["Security"])
		for _, run := range view.Runs {
			rounds++
			fmt.Fprintf(&runs, "- %s · %s · %s · %s\n", run.Run.RunID, run.Run.Role, run.Run.Commit, run.Run.ExecutionStatus)
			if run.Findings != nil {
				for _, item := range slices.Concat(run.Findings.Findings, run.Findings.NonBlocking) {
					fmt.Fprintf(&runs, "  - %s · %s · %s\n", item.ID, item.Tier, item.Text)
				}
			}
			for _, record := range run.Records {
				fmt.Fprintf(&runs, "  - %s · %s · %s %s %s\n", record.FindingID, record.Status, record.Basis, record.FixCommit, record.Verification)
			}
		}
	}
	fmt.Fprintf(&b, "\n## %s · %d\n%s", label("reviews"), rounds, runs.String())
	var items []board.ResidualView
	for _, card := range h.Cards {
		found, err := r.ListResiduals(board.ResidualFilter{Task: card.TaskID, State: "all", IncludeDeferred: true})
		if err != nil {
			return body, err
		}
		items = append(items, found...)
	}
	fmt.Fprintf(&b, "\n## %s · %d\n", label("residuals"), len(items))
	for _, item := range items {
		fmt.Fprintf(&b, "- %s · %s · %s · %s\n", item.TaskID, item.ItemID, item.EffectiveState, item.Text)
	}
	body.Body = b.String()
	return body, nil
}

func reportLabels(body board.HandoffReport) (func(string) string, error) {
	lang, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(body.Language)), "-")
	lang, _, _ = strings.Cut(lang, "_")
	switch lang {
	case "zh", "中文", "简体中文":
		lang = "cn"
	case "日本語":
		lang = "ja"
	case "english", "":
		lang = "en"
	case "한국어":
		lang = "ko"
	case "deutsch":
		lang = "de"
	}
	switch lang {
	case "cn", "en", "ja":
		return func(key string) string { return i18n.Text(lang, "handoff."+key) }, nil
	case "ko", "de":
		messages, err := i18n.Messages("handoff", lang)
		if err != nil {
			return nil, err
		}
		return func(key string) string { return messages["handoff."+key] }, nil
	}
	return func(key string) string {
		if label := body.Labels[key]; label != "" {
			return label
		}
		return "`" + key + "`"
	}, nil
}
