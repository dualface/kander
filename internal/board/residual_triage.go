package board

import (
	"regexp"
	"strings"
)

var residualLabelPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func residualAuthorFor(acceptMode bool, kind, author, decision string) (string, string, error) {
	if err := admitResidualTriageAuthorKind(acceptMode, kind); err != nil {
		return "", "", err
	}
	author, err := personField("author", author)
	if err != nil {
		return "", "", err
	}
	decisionNonblank := strings.TrimSpace(decision) != ""
	decisionValid := false
	cleanDecision := ""
	if kind == ResidualAuthorLeader {
		cleanDecision, err = residualText("decision", decision, maxResidualField, true)
		decisionValid = err == nil
	}
	if err := admitResidualTriageAuthor(acceptMode, kind, author != "", decisionValid, decisionNonblank); err != nil {
		return "", "", err
	}
	return author, cleanDecision, nil
}

func validateResidualCategories(categories []string) error {
	for _, c := range categories {
		if err := admitResidualAnyCategory(c); err != nil {
			return err
		}
	}
	return nil
}

func validateResidualFilter(f ResidualFilter) error {
	taskValid := true
	if f.Task != "" {
		id, err := NormalizeTaskID(f.Task)
		taskValid = err == nil && id == f.Task
	}
	groupValid := f.Group == "" || taskGroupRe.MatchString(f.Group)
	categoriesValid := true
	badCategory := ""
	for _, c := range f.Categories {
		if admitResidualAnyCategory(c) != nil {
			categoriesValid, badCategory = false, c
			break
		}
	}
	return admitResidualListFilter(f, taskValid, groupValid, categoriesValid, badCategory)
}
