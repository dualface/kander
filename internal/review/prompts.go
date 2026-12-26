package review

import (
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

const reviewTemplatesDir = "templates/review"

type reviewContractData struct {
	OmittedDiffs              bool
	Role                      string
	Scope                     string
	RoleRules                 string
	TierRules                 string
	StructuredFindingRules    string
	InspectionRules           string
	ReportLanguageRule        string
	LastMessageOutputContract string
}

type reviewBootstrapData struct {
	Role                   string
	Root                   string
	Base                   string
	Commit                 string
	EvidenceFile           string
	ContractFile           string
	TaskContext            string
	AutomaticReviewContext string
	CallerReviewContext    string
	RulesRoot              string
}

type incrementalScopeData struct {
	Base     string
	Commit   string
	Reviewed string
}

func renderReviewTemplate(name string, data any) (string, error) {
	paths, err := config.CurrentInstallPaths()
	if err != nil {
		paths = config.InstallPaths{}
	}
	out, err := config.RenderRulesTemplateSet(paths, reviewTemplatesDir, name, data, command.NoticeWriter("rules_embedded_fallback"))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out) + "\n", nil
}

var roleTemplates = map[string]string{
	"PMQA":     "role-pmqa.md",
	"Security": "role-security.md",
	"PM":       "role-pm.md",
	"QA":       "role-qa.md",
	"CSA":      "role-csa.md",
	"Hacker":   "role-hacker.md",
}

func roleRules(role string) (string, error) {
	name, ok := roleTemplates[role]
	if !ok {
		return "", nil
	}
	return renderReviewTemplate(name, nil)
}

func lastMessageOutputContract() (string, error) {
	text, err := renderReviewTemplate("last-message-output.md", nil)
	return strings.TrimSpace(text), err
}

type roleContract struct {
	Scope     string
	RoleRules string
	TierRules string
}

func buildRoleContract(ctx reviewContext, role string) (roleContract, error) {
	qualityReview := role == "PMQA" || role == "QA"
	scopeTemplate := "scope-full.md"
	if ctx.reviewed != "" {
		scopeTemplate = "scope-incremental.md"
		if qualityReview {
			scopeTemplate = "scope-incremental-qa.md"
		}
	}
	scope, err := renderReviewTemplate(scopeTemplate, incrementalScopeData{
		Base:     ctx.base,
		Reviewed: ctx.reviewed,
		Commit:   ctx.commit,
	})
	if err != nil {
		return roleContract{}, err
	}
	roles, err := roleRules(role)
	if err != nil {
		return roleContract{}, err
	}
	tiers, err := renderReviewTemplate("tiers.md", qualityReview)
	if err != nil {
		return roleContract{}, err
	}
	return roleContract{Scope: scope, RoleRules: roles, TierRules: tiers}, nil
}

type sharedContract struct {
	StructuredFindingRules    string
	ReportLanguageRule        string
	LastMessageOutputContract string
}

func buildSharedContract(ctx reviewContext) (sharedContract, error) {
	outputContract := ""
	var err error
	if config.ReviewLastMessageReport(ctx.agent) {
		if outputContract, err = lastMessageOutputContract(); err != nil {
			return sharedContract{}, err
		}
	}
	findings, err := renderReviewTemplate("structured-findings.md", nil)
	if err != nil {
		return sharedContract{}, err
	}
	language, err := reportLanguageRule(ctx.reportLanguage)
	if err != nil {
		return sharedContract{}, err
	}
	return sharedContract{StructuredFindingRules: findings, ReportLanguageRule: language, LastMessageOutputContract: outputContract}, nil
}

func buildReviewContract(ctx reviewContext) (string, error) {
	if ctx.role == combinedReviewRole {
		return buildCombinedReviewContract(ctx)
	}
	role, err := buildRoleContract(ctx, ctx.role)
	if err != nil {
		return "", err
	}
	shared, err := buildSharedContract(ctx)
	if err != nil {
		return "", err
	}
	return renderReviewTemplate("review-contract.md", reviewContractData{
		OmittedDiffs:              false,
		Role:                      ctx.role,
		Scope:                     role.Scope,
		RoleRules:                 role.RoleRules,
		TierRules:                 role.TierRules,
		StructuredFindingRules:    shared.StructuredFindingRules,
		InspectionRules:           ctx.settings.inspectionRules,
		ReportLanguageRule:        shared.ReportLanguageRule,
		LastMessageOutputContract: shared.LastMessageOutputContract,
	})
}

type combinedContractData struct {
	Scope                     string
	Roles                     []combinedRoleContractData
	StructuredFindingRules    string
	InspectionRules           string
	ReportLanguageRule        string
	LastMessageOutputContract string
}

type combinedRoleContractData struct {
	Role      string
	Marker    string
	RoleRules string
	TierRules string
}

func buildCombinedReviewContract(ctx reviewContext) (string, error) {
	shared, err := buildSharedContract(ctx)
	if err != nil {
		return "", err
	}
	data := combinedContractData{
		StructuredFindingRules:    shared.StructuredFindingRules,
		InspectionRules:           ctx.settings.inspectionRules,
		ReportLanguageRule:        shared.ReportLanguageRule,
		LastMessageOutputContract: shared.LastMessageOutputContract,
	}
	for _, name := range combinedRoles {
		role, err := buildRoleContract(ctx, name)
		if err != nil {
			return "", err
		}
		data.Scope = role.Scope
		data.Roles = append(data.Roles, combinedRoleContractData{Role: name, Marker: combinedRoleMarker(name), RoleRules: role.RoleRules, TierRules: role.TierRules})
	}
	return renderReviewTemplate("review-contract-combined.md", data)
}

func reportLanguageRule(language string) (string, error) {
	if language == "" {
		return "", nil
	}
	return renderReviewTemplate("report-language.md", struct{ Language string }{Language: language})
}

func buildPrompt(ctx reviewContext, evidenceFile, taskContext string) (string, error) {
	automatic, caller := reviewPromptContext(ctx)
	rulesRoot, _ := config.ContractRoot()
	return renderReviewTemplate("bootstrap.md", reviewBootstrapData{
		Role:                   ctx.role,
		Root:                   ctx.root,
		Base:                   ctx.base,
		Commit:                 ctx.commit,
		EvidenceFile:           evidenceFile,
		ContractFile:           filepath.Join(filepath.Dir(evidenceFile), config.ReviewContractFilename),
		TaskContext:            taskContext,
		AutomaticReviewContext: automatic,
		CallerReviewContext:    caller,
		RulesRoot:              rulesRoot,
	})
}

func reviewPromptContext(ctx reviewContext) (automatic, caller string) {
	if ctx.archive == nil || ctx.archive.run.PreviousRunID == "" {
		return "", ctx.reviewContext
	}
	source, supplement, err := board.SplitReviewContext([]byte(ctx.reviewContext))
	if err != nil {
		return "", ctx.reviewContext
	}
	return string(source), supplement
}
