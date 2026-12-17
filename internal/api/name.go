package api

// NameRequest is the body of POST /v1/sandboxes/{id}/name: the name the
// user gives the sandbox (SPEC 8.1).
type NameRequest struct {
	Name string `json:"name"`
}
