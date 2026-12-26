package board

import "strings"

// Ordered assessment values from lowest to highest.
var (
	Difficulties = []string{"routine", "standard", "hard", "frontier"}
	Risks        = []string{"low", "medium", "high", "critical"}
	Scales       = []string{"S", "M", "L"}
)

// Assessment holds the three card assessment fields or their legacy SIZE mapping.
type Assessment struct {
	Difficulty string
	Risk       string
	Scale      string
	Present    bool // the header carries the three lines
	Legacy     bool // read from SIZE through the legacy mapping
}

func assessmentRank(values []string, value string) (int, bool) {
	for i, candidate := range values {
		if candidate == value {
			return i, true
		}
	}
	return -1, false
}

// ValidDifficulty reports whether value is an allowed DIFFICULTY value.
func ValidDifficulty(value string) bool {
	_, ok := assessmentRank(Difficulties, value)
	return ok
}

// ValidRisk reports whether value is an allowed RISK value.
func ValidRisk(value string) bool {
	_, ok := assessmentRank(Risks, value)
	return ok
}

// ValidScale reports whether value is an allowed SCALE value.
func ValidScale(value string) bool {
	_, ok := assessmentRank(Scales, value)
	return ok
}

// DeriveSize derives SIZE from DIFFICULTY and SCALE.
// DIFFICULTY hard/frontier or SCALE L decides "large" even when the other is
// empty; routine/standard with S/M decides "small"; otherwise decided is false.
func DeriveSize(difficulty, scale string) (size string, decided bool) {
	if difficulty == "hard" || difficulty == "frontier" || scale == "L" {
		return "large", true
	}
	if (difficulty == "routine" || difficulty == "standard") && (scale == "S" || scale == "M") {
		return "small", true
	}
	return "", false
}

func hasAnyAssessmentLine(text string) bool {
	return len(fieldLines(text, FieldDifficulty)) > 0 ||
		len(fieldLines(text, FieldRisk)) > 0 ||
		len(fieldLines(text, FieldScale)) > 0
}

func legacyAssessment(size string) Assessment {
	if size == "small" {
		return Assessment{Difficulty: "standard", Risk: "low", Scale: "S", Legacy: true}
	}
	return Assessment{Difficulty: "hard", Risk: "high", Scale: "M", Legacy: true}
}

// AssessmentOf reads DIFFICULTY, RISK, and SCALE from a card header.
// For a legacy card without any of the three lines, it maps SIZE
// (large -> hard/high/M, small -> standard/low/S) and sets Legacy.
func AssessmentOf(entryKind, text string) (Assessment, error) {
	dLines := fieldLines(text, FieldDifficulty)
	rLines := fieldLines(text, FieldRisk)
	sLines := fieldLines(text, FieldScale)
	if len(dLines) == 0 && len(rLines) == 0 && len(sLines) == 0 {
		size := entryKind
		if len(fieldLines(text, FieldSize)) > 0 {
			var err error
			size, err = CardTextSize(text)
			if err != nil {
				return Assessment{}, err
			}
		} else if size != "small" {
			size = "large"
		}
		return legacyAssessment(size), nil
	}
	if len(dLines) != 1 || len(rLines) != 1 || len(sLines) != 1 {
		return Assessment{}, kanbanError("board.assessment_invalid",
			FieldDifficulty+", "+FieldRisk+", "+FieldScale,
			"DIFFICULTY ("+strings.Join(Difficulties, "|")+"), RISK ("+strings.Join(Risks, "|")+"), SCALE ("+strings.Join(Scales, "|")+")",
		)
	}
	d := MetadataFrom(text, FieldDifficulty)
	r := MetadataFrom(text, FieldRisk)
	s := MetadataFrom(text, FieldScale)
	if d != "" && !ValidDifficulty(d) {
		return Assessment{}, kanbanError("board.assessment_invalid", FieldDifficulty, strings.Join(Difficulties, ", "))
	}
	if r != "" && !ValidRisk(r) {
		return Assessment{}, kanbanError("board.assessment_invalid", FieldRisk, strings.Join(Risks, ", "))
	}
	if s != "" && !ValidScale(s) {
		return Assessment{}, kanbanError("board.assessment_invalid", FieldScale, strings.Join(Scales, ", "))
	}
	return Assessment{Difficulty: d, Risk: r, Scale: s, Present: true}, nil
}

// UsesReport reports whether completion needs report.md instead of SUMMARY:
// SCALE M or L for a card with the assessment lines, SIZE large for a legacy card.
func UsesReport(entryKind, text string) bool {
	if a, err := AssessmentOf(entryKind, text); err == nil && a.Present {
		switch a.Scale {
		case "M", "L":
			return true
		case "S":
			return false
		}
	}
	if len(fieldLines(text, FieldSize)) == 1 {
		return MetadataFrom(text, FieldSize) == "large"
	}
	return entryKind != "small"
}

func validateAssessmentValues(a Assessment) error {
	if a.Difficulty != "" && !ValidDifficulty(a.Difficulty) {
		return kanbanError("board.assessment_invalid", FieldDifficulty, strings.Join(Difficulties, ", "))
	}
	if a.Risk != "" && !ValidRisk(a.Risk) {
		return kanbanError("board.assessment_invalid", FieldRisk, strings.Join(Risks, ", "))
	}
	if a.Scale != "" && !ValidScale(a.Scale) {
		return kanbanError("board.assessment_invalid", FieldScale, strings.Join(Scales, ", "))
	}
	return nil
}

func resolveCreateSize(large bool, assessment *Assessment) (size string, includeSmallExtra bool, err error) {
	if assessment == nil {
		if large {
			return "large", false, nil
		}
		return "small", true, nil
	}
	if err := validateAssessmentValues(*assessment); err != nil {
		return "", false, err
	}
	derived, decided := DeriveSize(assessment.Difficulty, assessment.Scale)
	if decided {
		if large && derived != "large" {
			return "", false, kanbanError("board.size_conflicts_assessment", "large", derived)
		}
		size = derived
	} else if large {
		size = "large"
	} else {
		size = "small"
	}
	if assessment.Scale != "" {
		includeSmallExtra = assessment.Scale == "S"
	} else {
		includeSmallExtra = size == "small"
	}
	return size, includeSmallExtra, nil
}

func validateAssessment(text string) error {
	if !hasAnyAssessmentLine(text) {
		return nil
	}
	a, err := AssessmentOf("large", text)
	if err != nil {
		return err
	}
	var missing []string
	if a.Difficulty == "" {
		missing = append(missing, FieldDifficulty)
	}
	if a.Risk == "" {
		missing = append(missing, FieldRisk)
	}
	if a.Scale == "" {
		missing = append(missing, FieldScale)
	}
	if len(missing) > 0 {
		return kanbanError("board.assessment_required", strings.Join(missing, ", "))
	}
	derived, decided := DeriveSize(a.Difficulty, a.Scale)
	if decided {
		stored := MetadataFrom(text, FieldSize)
		if len(fieldLines(text, FieldSize)) != 1 || stored != derived {
			return withUpdateHint(kanbanError("board.size_not_derived", stored, derived), "board.todo_hint_size_derived")
		}
	}
	return nil
}

// ApplyAssessment validates assessment lines in next against old and rewrites
// SIZE to the derived value when decided. It is exported so the server can
// compute the exact post-derivation body for idempotent replay checks.
func ApplyAssessment(id, old, next string) (string, error) {
	return applyAssessment(id, old, next)
}

// DeriveSpecSize returns submitted with its SIZE line rewritten to the derived
// value when assessment lines decide it, matching the line endings of current.
// The server uses this to recognize idempotent putDocument replays whose stored
// body has the derived SIZE.
func DeriveSpecSize(submitted, current string) string {
	crlf := strings.Contains(current, "\r\n")
	norm := lfLineEndings(submitted)
	if a, err := AssessmentOf("large", norm); err == nil && a.Present {
		if derived, decided := DeriveSize(a.Difficulty, a.Scale); decided {
			if updated, err := setMetadata(norm, FieldSize, derived); err == nil {
				norm = updated
			}
		}
	}
	if crlf {
		return strings.ReplaceAll(norm, "\n", "\r\n")
	}
	return norm
}

func applyAssessment(id, old, next string) (string, error) {
	oldHas := hasAnyAssessmentLine(old)
	nextHas := hasAnyAssessmentLine(next)
	if oldHas {
		for _, field := range []string{FieldDifficulty, FieldRisk, FieldScale} {
			if len(fieldLines(old, field)) > 0 && len(fieldLines(next, field)) == 0 {
				return "", kanbanError("board.assessment_removed", field)
			}
		}
	}
	if !nextHas {
		return next, nil
	}
	a, err := AssessmentOf("large", next)
	if err != nil {
		if berr, ok := err.(*Error); ok {
			return "", withUpdateHint(berr, "board.update_hint_assessment_invalid")
		}
		return "", err
	}
	derived, decided := DeriveSize(a.Difficulty, a.Scale)
	if !decided {
		if sizeLines := fieldLines(next, FieldSize); len(sizeLines) > 0 {
			nextSize := MetadataFrom(next, FieldSize)
			if len(sizeLines) != 1 || (nextSize != "small" && nextSize != "large") {
				return "", kanbanError("board.size_invalid", id)
			}
		}
		return next, nil
	}
	sizeLines := fieldLines(next, FieldSize)
	if len(sizeLines) > 1 {
		return "", kanbanError("board.size_invalid", id)
	}
	nextSize := MetadataFrom(next, FieldSize)
	if len(sizeLines) == 1 && nextSize != "small" && nextSize != "large" {
		return "", kanbanError("board.size_invalid", id)
	}
	oldSize := MetadataFrom(old, FieldSize)
	if len(sizeLines) == 1 && nextSize != oldSize && nextSize != derived {
		return "", withUpdateHint(kanbanError("board.size_not_derived", nextSize, derived), "board.update_hint_size_derived")
	}
	if nextSize != derived {
		next, err = setMetadata(next, FieldSize, derived)
		if err != nil {
			return "", err
		}
	}
	return next, nil
}

func checkAssessmentNotLowered(old, next string) error {
	if !hasAnyAssessmentLine(next) {
		return nil
	}
	oldA, err := AssessmentOf("large", old)
	if err != nil {
		return err
	}
	nextA, err := AssessmentOf("large", next)
	if err != nil {
		return err
	}
	checks := []struct {
		field  string
		values []string
		before string
		after  string
	}{
		{FieldDifficulty, Difficulties, oldA.Difficulty, nextA.Difficulty},
		{FieldRisk, Risks, oldA.Risk, nextA.Risk},
		{FieldScale, Scales, oldA.Scale, nextA.Scale},
	}
	for _, c := range checks {
		if c.before == "" {
			continue
		}
		beforeRank, okBefore := assessmentRank(c.values, c.before)
		if !okBefore {
			continue
		}
		afterRank, okAfter := assessmentRank(c.values, c.after)
		if !okAfter || afterRank < beforeRank {
			return withUpdateHint(
				kanbanError("board.assessment_lowered", c.field, c.before, c.after),
				"board.update_hint_assessment_lowered",
			)
		}
	}
	return nil
}
