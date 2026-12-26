package board

import (
	"path"
	"reflect"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/reviewmechanical"
)

// ReviewMechanicalAssessment is the closing main agent's independent judgment,
// separate from both the reviewer's label and the executing author's record.
// Facts record the category-specific verification; Git binds its exact scope.
type ReviewMechanicalAssessment struct {
	RecordID         string     `json:"record_id"`
	Finding          FindingRef `json:"finding"`
	TaskID           string     `json:"task_id"`
	Author           string     `json:"author"`
	Category         string     `json:"category"`
	ReportedCategory string     `json:"reported_category"`
	ReportHash       string     `json:"report_hash"`
	FixCommit        string     `json:"fix_commit"`
	Basis            string     `json:"basis"`
	Facts            string     `json:"facts"`
	Paths            []string   `json:"paths"`
	DiffHash         string     `json:"diff_hash"`
}

type ReviewMechanicalGit struct {
	RecordID string   `json:"record_id"`
	RunID    string   `json:"run_id"`
	TaskID   string   `json:"task_id"`
	From     string   `json:"from"`
	To       string   `json:"to"`
	Paths    []string `json:"paths"`
	DiffHash string   `json:"diff_hash"`
}

type assessmentKey struct{ run, record, task string }

func mechanicalAllows(event reviewmechanical.Event) bool {
	p := reviewmechanical.Params{}
	_, ok := reviewmechanical.Step(reviewmechanical.Initial(p), event, p)
	return ok
}

// ReviewRoleFixedRecords returns the latest fixed dispositions per finding and
// task in every successful run of a role, using the same selection as closure.
func ReviewRoleFixedRecords(v ReviewBatchView, role string) []ReviewDisposition {
	var records []ReviewDisposition
	for _, rv := range v.Runs {
		if rv.Run.Role != role || rv.Run.ExecutionStatus != "ok" {
			continue
		}
		for _, d := range latestViewRecords(rv) {
			if d.Status == "fixed" {
				records = append(records, d)
			}
		}
	}
	return records
}

// ReviewMechanicalClaims rejects a bare mechanical label. It requires a main
// agent's separately attributed, category-specific assessment of each exception.
// It does not infer semantic correctness from a reviewer label or a Git hash.
func ReviewMechanicalClaims(v ReviewBatchView, r ReviewCloseRequest) ([]ReviewMechanicalGit, error) {
	assessments := map[assessmentKey]ReviewMechanicalAssessment{}
	for _, a := range r.Mechanical {
		key := assessmentKey{a.Finding.RunID, a.RecordID, a.TaskID}
		if _, exists := assessments[key]; !mechanicalAllows(reviewmechanical.InsertKey{Unused: !exists}) {
			return nil, reviewError("duplicate mechanical assessment")
		}
		assessments[key] = a
	}
	var claims []ReviewMechanicalGit
	for _, rv := range v.Runs {
		if r.Roles[rv.Run.Role].RunID != rv.Run.RunID || rv.Findings == nil {
			continue
		}
		items := map[string]ReviewFinding{}
		for _, f := range rv.Findings.all() {
			items[f.ID] = f
		}
		for _, d := range latestViewRecords(rv) {
			item := items[d.FindingID]
			if d.Status != "fixed" || !mustFix(item.Tier) || d.Mechanical == "" {
				continue
			}
			key := assessmentKey{d.RunID, d.RecordID, d.TaskID}
			a, ok := assessments[key]
			if !mechanicalAllows(reviewmechanical.Attribute{
				Present: ok, SameAuthor: a.Author == r.Author, NamedAuthor: strings.TrimSpace(a.Author) != "",
				SameFinding: a.Finding.FindingID == item.ID, SameCategory: a.Category == d.Mechanical,
			}) || !mechanicalAllows(reviewmechanical.Justify{
				ReportedCategory: a.ReportedCategory == item.Mechanical, ReportHash: a.ReportHash == d.ReportHash,
				FixCommit: a.FixCommit == d.FixCommit, Basis: strings.TrimSpace(a.Basis) != "", Facts: strings.TrimSpace(a.Facts) != "",
			}) {
				return nil, reviewError("mechanical exception requires independent main-agent classification and verification: " + strings.Join([]string{key.run, key.record, key.task}, "/"))
			}
			if !mechanicalAllows(reviewmechanical.Scope{
				DigestLength: len(a.DiffHash) == 64, Hex: strings.Trim(a.DiffHash, "0123456789abcdef") == "",
				Nonempty: len(a.Paths) > 0, Sorted: slices.IsSorted(a.Paths),
				Unique: len(slices.Compact(slices.Clone(a.Paths))) == len(a.Paths),
			}) {
				return nil, reviewError("mechanical diff hash and sorted unique scope required")
			}
			for _, name := range a.Paths {
				if !mechanicalAllows(reviewmechanical.Path{
					Named:    name != "." && name != ".." && name != "",
					Relative: !strings.HasPrefix(name, "../") && !strings.HasPrefix(name, "/"),
					Clean:    path.Clean(name) == name, SafeBytes: !strings.ContainsAny(name, "\\\x00\r\n"),
				}) {
					return nil, reviewError("mechanical scope must use repository-relative paths")
				}
			}
			claims = append(claims, ReviewMechanicalGit{d.RecordID, d.RunID, d.TaskID, rv.Run.Commit, d.FixCommit, a.Paths, a.DiffHash})
			delete(assessments, key)
		}
	}
	if !mechanicalAllows(reviewmechanical.Finish{Exhausted: len(assessments) == 0}) {
		return nil, reviewError("unreferenced mechanical assessment")
	}
	return claims, nil
}

func verifyMechanicalEvidence(v ReviewBatchView, r ReviewCloseRequest, evidence ReviewGitEvidence) error {
	claims, err := ReviewMechanicalClaims(v, r)
	if err != nil {
		return err
	}
	if !mechanicalAllows(reviewmechanical.BindEvidence{
		SameCount: len(claims) == len(evidence.Mechanical), SameClaims: reflect.DeepEqual(claims, evidence.Mechanical),
	}) {
		return reviewError("mechanical Git evidence binding")
	}
	return nil
}
