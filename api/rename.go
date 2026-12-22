package api

type ProjectRename struct {
	ExpectedName string `json:"expected_name"`
	NewName      string `json:"new_name"`
}
