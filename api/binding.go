package api

// ProjectBindingUpdate compares the current repository binding before replacing
// it. Remote is an origin URL or a canonical local repository identity.
type ProjectBindingUpdate struct {
	ExpectedRemote string `json:"expected_remote"`
	Remote         string `json:"remote"`
}
