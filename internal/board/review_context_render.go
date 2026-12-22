package board

import "fmt"

const incrementalIndexTextRunes = 160

type incrementalDisposition struct {
	FindingID    string            `json:"finding_id"`
	Status       string            `json:"status"`
	Ground       string            `json:"ground,omitempty"`
	Basis        string            `json:"basis,omitempty"`
	FixCommit    string            `json:"fix_commit,omitempty"`
	Verification string            `json:"verification,omitempty"`
	Mechanical   string            `json:"mechanical,omitempty"`
	Waiver       *ReviewWaiver     `json:"waiver,omitempty"`
	Withdrawal   *ReviewWithdrawal `json:"withdrawal,omitempty"`
}

type incrementalIndexEntry struct {
	RunID     string `json:"run_id"`
	FindingID string `json:"finding_id"`
	Status    string `json:"status"`
	Ground    string `json:"ground,omitempty"`
	FixCommit string `json:"fix_commit,omitempty"`
	Text      string `json:"text"`
	Basis     string `json:"basis,omitempty"`
}

func renderIncrementalContext(run ReviewRun, report []byte, findings ReviewFindings, records []ReviewDisposition, view ReviewBatchView) []byte {
	out := fmt.Appendf(nil, "PREVIOUS_RUN_ID: %s\nPrior report (verbatim):\n%s\nAuthor dispositions of the prior run (latest record per finding):\n%s",
		run.RunID, report, reviewJSON(priorDispositions(findings, records)))
	if index := earlierFindingIndex(run, view); len(index) > 0 {
		out = fmt.Appendf(out, "\nEarlier findings of this role in the batch (index):\n%s", reviewJSON(index))
	}
	return out
}

func priorDispositions(findings ReviewFindings, records []ReviewDisposition) []incrementalDisposition {
	latest := latestFindingRecords(records)
	out := []incrementalDisposition{}
	for _, item := range findings.all() {
		d := latest[item.ID]
		out = append(out, incrementalDisposition{
			FindingID: item.ID, Status: d.Status, Ground: d.Ground, Basis: d.Basis, FixCommit: d.FixCommit,
			Verification: d.Verification, Mechanical: d.Mechanical, Waiver: d.Waiver, Withdrawal: d.Withdrawal,
		})
	}
	return out
}

func earlierFindingIndex(run ReviewRun, view ReviewBatchView) []incrementalIndexEntry {
	var out []incrementalIndexEntry
	for _, earlier := range earlierRoleRuns(run, view) {
		if earlier.Findings == nil {
			continue
		}
		latest := latestFindingRecords(earlier.Records)
		for _, item := range earlier.Findings.all() {
			d := latest[item.ID]
			entry := incrementalIndexEntry{
				RunID: earlier.Run.RunID, FindingID: item.ID, Status: d.Status, Ground: d.Ground,
				FixCommit: d.FixCommit, Text: firstRunes(item.Text, incrementalIndexTextRunes),
			}
			if d.Status == "rejected" || d.Status == "waived" {
				entry.Basis = d.Basis
			}
			out = append(out, entry)
		}
	}
	return out
}

func earlierRoleRuns(run ReviewRun, view ReviewBatchView) []ReviewRunView {
	others := map[string]ReviewRunView{}
	for _, v := range view.Runs {
		if v.Run.Role == run.Role && v.Run.RunID != run.RunID {
			others[v.Run.RunID] = v
		}
	}
	var out []ReviewRunView
	for id := run.PreviousRunID; id != ""; {
		v, ok := others[id]
		if !ok {
			break
		}
		out = append(out, v)
		delete(others, id)
		id = v.Run.PreviousRunID
	}
	for _, v := range view.Runs {
		if _, ok := others[v.Run.RunID]; ok {
			out = append(out, v)
		}
	}
	return out
}

func latestFindingRecords(records []ReviewDisposition) map[string]ReviewDisposition {
	latest := map[string]ReviewDisposition{}
	for _, d := range records {
		latest[d.FindingID] = d
	}
	return latest
}

func firstRunes(text string, limit int) string {
	runes := []rune(text)
	return string(runes[:min(limit, len(runes))])
}
