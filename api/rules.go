package api

import "time"

const (
	RulesOfferRoute    = "/api/v1/rules/offer"
	RulesPackagesRoute = "/api/v1/rules/packages"
	RulesPackageRoute  = RulesPackagesRoute + "/{package}"
	HostRulesRoute     = "/api/v1/hosts/rules"
	RulesStatusRoute   = "/api/v1/rules/status"
)

const CodeRulesPackageUnknown = "rules_package_unknown"

const (
	RulesOfferNone         = "none"
	RulesOfferAvailable    = "available"
	RulesOfferKanderTooOld = "kander_too_old"
)

const (
	RulesResultInstalled          = "installed"
	RulesResultCurrent            = "current"
	RulesResultKanderTooOld       = "kander_too_old"
	RulesResultUnsupportedInstall = "unsupported_install"
	RulesResultFailed             = "failed"

	RulesCodeDownloadFailed = "download_failed"
	RulesCodePackageInvalid = "package_invalid"
	RulesCodeWriteFailed    = "write_failed"
)

func ValidRulesResult(result string) bool {
	switch result {
	case RulesResultInstalled, RulesResultCurrent, RulesResultKanderTooOld, RulesResultUnsupportedInstall, RulesResultFailed:
		return true
	}
	return false
}

func ValidRulesFailureCode(code string) bool {
	switch code {
	case RulesCodeDownloadFailed, RulesCodePackageInvalid, RulesCodeWriteFailed:
		return true
	}
	return false
}

type RulesPackageSummary struct {
	Name             string `json:"name"`
	RulesVersion     string `json:"rules_version"`
	Revision         int    `json:"revision"`
	MinKanderVersion string `json:"min_kander_version"`
	Size             int64  `json:"size"`
	SHA256           string `json:"sha256"`
	Changelog        string `json:"changelog"`
}

type RulesOffer struct {
	Enabled bool                 `json:"enabled"`
	Status  string               `json:"status"`
	Package *RulesPackageSummary `json:"package,omitempty"`
}

type RulesInstalledVersion struct {
	RulesVersion string `json:"rules_version"`
	Revision     int    `json:"revision"`
}

type HostRulesReport struct {
	ClientID      string                 `json:"client_id"`
	Name          string                 `json:"name"`
	WorkerID      string                 `json:"worker_id,omitempty"`
	KanderVersion string                 `json:"kander_version,omitempty"`
	Package       string                 `json:"package,omitempty"`
	Result        string                 `json:"result"`
	Code          string                 `json:"code,omitempty"`
	Message       string                 `json:"message,omitempty"`
	Installed     *RulesInstalledVersion `json:"installed,omitempty"`
	ChangedFiles  []string               `json:"changed_files,omitempty"`
}

type HostRulesRecord struct {
	ClientID      string                 `json:"client_id"`
	Name          string                 `json:"name"`
	WorkerID      string                 `json:"worker_id,omitempty"`
	KanderVersion string                 `json:"kander_version,omitempty"`
	Package       string                 `json:"package,omitempty"`
	Result        string                 `json:"result"`
	Code          string                 `json:"code,omitempty"`
	Message       string                 `json:"message,omitempty"`
	Installed     *RulesInstalledVersion `json:"installed,omitempty"`
	ChangedFiles  []string               `json:"changed_files,omitempty"`
	UpdatedAt     time.Time              `json:"updated_at,omitzero"`
}

type RulesStatusHost struct {
	ClientID      string           `json:"client_id"`
	Name          string           `json:"name"`
	KanderVersion string           `json:"kander_version"`
	Online        bool             `json:"online"`
	Report        *HostRulesRecord `json:"report,omitempty"`
}

type RulesStatus struct {
	Enabled   bool                  `json:"enabled"`
	LastCheck time.Time             `json:"last_check,omitzero"`
	LastError string                `json:"last_error,omitempty"`
	Packages  []RulesPackageSummary `json:"packages"`
	Hosts     []RulesStatusHost     `json:"hosts"`
}

type RulesUpdatedEventData struct {
	HostName              string   `json:"host_name"`
	ClientID              string   `json:"client_id"`
	Package               string   `json:"package"`
	RulesVersion          string   `json:"rules_version"`
	Revision              int      `json:"revision"`
	ChangedFiles          []string `json:"changed_files"`
	ChangedFilesTotal     int      `json:"changed_files_total"`
	ChangedFilesTruncated bool     `json:"changed_files_truncated,omitzero"`
}
