package issue

import (
	"net/url"
	"strconv"
	"strings"
)

const (
	maxHostLength = 253
	maxSegmentLen = 100
)

type Repository struct {
	Host    string
	Owner   string
	Name    string
	URL     string
	Private bool
	Remote  string
}

type RepositoryRef struct {
	Host  string
	Owner string
	Name  string
}

func (r RepositoryRef) String() string {
	if r.Host == "" {
		return r.Owner + "/" + r.Name
	}
	return r.Host + "/" + r.Owner + "/" + r.Name
}

func (r Repository) Validate() error {
	host, err := NormalizeHost(r.Host)
	if err != nil || host != r.Host {
		return NewError(ErrorInvalidReference, "host", Sanitize(r.Host))
	}
	if err := validateOwner(r.Owner); err != nil {
		return NewError(ErrorInvalidReference, "owner", Sanitize(r.Owner))
	}
	if err := validateRepositoryName(r.Name); err != nil {
		return NewError(ErrorInvalidReference, "repository", Sanitize(r.Name))
	}
	parsed, err := url.Parse(r.URL)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Host == "" {
		return NewError(ErrorInvalidResponse, "url", Sanitize(r.URL))
	}
	if !strings.EqualFold(parsed.Host, r.Host) {
		return NewError(ErrorInvalidResponse, "url", Sanitize(r.URL))
	}
	if strings.Trim(parsed.Path, "/") != r.Owner+"/"+r.Name {
		return NewError(ErrorInvalidResponse, "url", Sanitize(r.URL))
	}
	return nil
}

func (r Repository) IssueURL(number int) (string, error) {
	if err := r.Validate(); err != nil {
		return "", err
	}
	if number <= 0 {
		return "", NewError(ErrorInvalidQuery, "number", strconv.Itoa(number))
	}
	return "https://" + r.Host + "/" + r.Owner + "/" + r.Name + "/issues/" + strconv.Itoa(number), nil
}

func ParseRepositoryRef(value string) (RepositoryRef, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return RepositoryRef{}, NewError(ErrorInvalidReference, "repo", "")
	}
	if !printableASCII(trimmed) {
		return RepositoryRef{}, NewError(ErrorInvalidReference, "repo", Sanitize(trimmed))
	}
	parts := strings.Split(trimmed, "/")
	var ref RepositoryRef
	switch len(parts) {
	case 2:
		ref.Owner, ref.Name = parts[0], parts[1]
	case 3:
		host, err := NormalizeHost(parts[0])
		if err != nil {
			return RepositoryRef{}, referenceHostError(err, trimmed)
		}
		ref.Host = host
		ref.Owner, ref.Name = parts[1], parts[2]
	default:
		return RepositoryRef{}, NewError(ErrorInvalidReference, "repo", Sanitize(trimmed))
	}
	if err := validateOwner(ref.Owner); err != nil {
		return RepositoryRef{}, NewError(ErrorInvalidReference, "repo", Sanitize(trimmed))
	}
	name := trimRepositorySuffix(ref.Name)
	if err := validateRepositoryName(name); err != nil {
		return RepositoryRef{}, NewError(ErrorInvalidReference, "repo", Sanitize(trimmed))
	}
	ref.Name = name
	return ref, nil
}

func ParseRemoteURL(raw string) (RepositoryRef, bool, error) {
	value := strings.TrimSpace(raw)
	if value == "" || !printableASCII(value) {
		return RepositoryRef{}, false, nil
	}
	if strings.Contains(value, "://") {
		parsed, err := url.Parse(value)
		if err != nil {
			return RepositoryRef{}, false, nil
		}
		switch parsed.Scheme {
		case "http", "https", "ssh", "git", "git+ssh", "git+https":
		default:
			return RepositoryRef{}, false, nil
		}
		if parsed.User != nil {
			if password, hasPassword := parsed.User.Password(); hasPassword && password != "" {
				return RepositoryRef{}, false, NewError(ErrorInsecureRemote, "remote", "")
			}
			if strings.Contains(parsed.User.Username(), ":") {
				return RepositoryRef{}, false, NewError(ErrorInsecureRemote, "remote", "")
			}
		}
		return refFromHostPath(parsed.Host, parsed.Path)
	}
	if at := strings.Index(value, "@"); at > 0 {
		user := value[:at]
		rest := value[at+1:]
		colon := strings.Index(rest, ":")
		if colon > 0 && !strings.Contains(rest[:colon], "/") {
			if strings.Contains(user, ":") {
				return RepositoryRef{}, false, NewError(ErrorInsecureRemote, "remote", "")
			}
			return refFromHostPath(rest[:colon], rest[colon+1:])
		}
	}
	return RepositoryRef{}, false, nil
}

func refFromHostPath(host, path string) (RepositoryRef, bool, error) {
	trimmedPath := strings.Trim(strings.TrimSpace(path), "/")
	if trimmedPath == "" {
		return RepositoryRef{}, false, nil
	}
	segments := strings.Split(trimmedPath, "/")
	if len(segments) != 2 {
		return RepositoryRef{}, false, nil
	}
	normalizedHost, err := NormalizeHost(host)
	if err != nil {
		if structured, ok := err.(*Error); ok && structured.Kind == ErrorUnsupportedHost {
			return RepositoryRef{}, false, structured
		}
		return RepositoryRef{}, false, nil
	}
	if err := validateOwner(segments[0]); err != nil {
		return RepositoryRef{}, false, nil
	}
	name := trimRepositorySuffix(segments[1])
	if err := validateRepositoryName(name); err != nil {
		return RepositoryRef{}, false, nil
	}
	return RepositoryRef{Host: normalizedHost, Owner: segments[0], Name: name}, true, nil
}

func NormalizeHost(host string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(host))
	if value == "" || len(value) > maxHostLength {
		return "", NewError(ErrorInvalidReference, "host", "")
	}
	if strings.ContainsAny(value, " \t\r\n@/\\?#%") {
		return "", NewError(ErrorInvalidReference, "host", "")
	}
	if index := strings.LastIndex(value, ":"); index >= 0 {
		if digitsOnly(value[index+1:]) {
			return "", NewError(ErrorUnsupportedHost, "host", Sanitize(value))
		}
		return "", NewError(ErrorInvalidReference, "host", "")
	}
	for label := range strings.SplitSeq(value, ".") {
		if label == "" || len(label) > 63 {
			return "", NewError(ErrorInvalidReference, "host", "")
		}
		for index, char := range label {
			switch {
			case char >= 'a' && char <= 'z', char >= '0' && char <= '9':
			case char == '-' && index != 0 && index != len(label)-1:
			default:
				return "", NewError(ErrorInvalidReference, "host", "")
			}
		}
	}
	return value, nil
}

func referenceHostError(err error, reference string) *Error {
	if structured, ok := err.(*Error); ok && structured.Kind == ErrorUnsupportedHost {
		return structured
	}
	return NewError(ErrorInvalidReference, "repo", Sanitize(reference))
}

func validateOwner(owner string) error {
	return validateSegment(owner, "owner")
}

func validateRepositoryName(name string) error {
	return validateSegment(name, "repository")
}

func validateSegment(value, kind string) error {
	if value == "" || len(value) > maxSegmentLen {
		return NewError(ErrorInvalidReference, kind, "")
	}
	if value == "." || value == ".." {
		return NewError(ErrorInvalidReference, kind, "")
	}
	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9':
		case char == '-' || char == '_' || char == '.':
		default:
			return NewError(ErrorInvalidReference, kind, "")
		}
	}
	return nil
}

func trimRepositorySuffix(name string) string {
	trimmed := strings.TrimSpace(name)
	if len(trimmed) > 4 && strings.EqualFold(trimmed[len(trimmed)-4:], ".git") {
		return trimmed[:len(trimmed)-4]
	}
	return trimmed
}

func digitsOnly(value string) bool {
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return value != ""
}

func printableASCII(value string) bool {
	for _, char := range value {
		if char < 0x20 || char > 0x7e {
			return false
		}
	}
	return true
}
