package client

import "fmt"

// The API's shapes are generated into types.gen.go from api/openapi.yaml (make client-types). This
// file holds what the document cannot say: methods on those types, and the few answers the client
// reads with more than the body.

// Display is a person's name, or their email when they have none.
func (p Owner) Display() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Email
}

func (d *Deploy) String() string { return fmt.Sprintf("v%d", d.Version) }

// PlanAnswer is what planning answers: the plan to send and commit, or unchanged when the folder
// already holds what its base holds.
type PlanAnswer struct {
	PlanAccepted
	Unchanged bool `json:"unchanged"`
}

// ImportResult is an import's report and the HTTP status it came with: 200, 409, 422 or 507.
type ImportResult struct {
	ImportReport
	Status int `json:"-"`
}

// DeleteResult is a delete's report and the HTTP status it came with.
type DeleteResult struct {
	DeleteReport
	Status int `json:"-"`
}

// Val is what p points at, or the zero value when p is nil: an optional field read as a value.
func Val[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// NonZero points at v, or is nil when v is its type's zero value: an optional field left out when
// empty, as omitempty did on a plain field.
func NonZero[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

// Ptr points at v: an optional field given.
func Ptr[T any](v T) *T { return &v }
