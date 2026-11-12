package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Making a version from changes (design 2026-11-11 section 6.3): plan, send, commit.

// PlanFile is one changed path: content inline, or its sha256 and size. A nil *PlanFile removes it.
type PlanFile struct {
	Content  *string `json:"content,omitempty"`
	Encoding string  `json:"encoding,omitempty"`
	SHA256   string  `json:"sha256,omitempty"`
	Size     int64   `json:"size,omitempty"`
}

// PlanBody is a plan. Type, Slug, Name, Visibility and Retention apply to a new drop only.
type PlanBody struct {
	Type       string               `json:"type,omitempty"`
	Slug       string               `json:"slug,omitempty"`
	Name       *string              `json:"name,omitempty"`
	Visibility string               `json:"visibility,omitempty"`
	Retention  string               `json:"retention,omitempty"`
	Base       string               `json:"base,omitempty"`
	Note       string               `json:"note,omitempty"`
	Publish    *bool                `json:"publish,omitempty"`
	Changes    map[string]*PlanFile `json:"changes"`
}

// PlanAnswer is an open plan, or Unchanged when the changes leave the base as it is.
type PlanAnswer struct {
	Deploy    string    `json:"deploy"`
	Slug      string    `json:"slug"`
	Need      []string  `json:"need"`
	ExpiresAt time.Time `json:"expiresAt"`
	Unchanged bool      `json:"unchanged"`
}

// Plan plans a version of slug, or of a new drop when slug is "".
func (c *Client) Plan(ctx context.Context, slug string, body PlanBody) (*PlanAnswer, error) {
	path := "/api/v1/drops"
	if slug != "" {
		path = dropPath(slug) + "/deploys"
	}
	var a PlanAnswer
	if err := c.JSON(ctx, http.MethodPost, path, body, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

func deployPath(id string) string { return "/api/v1/deploys/" + url.PathEscape(id) }

// SendFile sends one needed file's bytes.
func (c *Client) SendFile(ctx context.Context, deployID, path string, body io.Reader, size int64) error {
	res, err := c.requestSized(ctx, http.MethodPut, deployPath(deployID)+"/files/"+EscapePath(path), body, size, "application/octet-stream")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		return ProblemOf(res)
	}
	return nil
}

// SendZip sends the needed files as one zip of just those paths.
func (c *Client) SendZip(ctx context.Context, deployID string, body io.Reader, size int64) error {
	res, err := c.requestSized(ctx, http.MethodPost, deployPath(deployID)+"/files", body, size, "application/zip")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		return ProblemOf(res)
	}
	return nil
}

func (c *Client) requestSized(ctx context.Context, method, path string, body io.Reader, size int64, contentType string) (*http.Response, error) {
	return c.request(ctx, method, path, body, contentType, size)
}

// Deploy is a version as getDeploy answers it.
type Deploy struct {
	ID      string   `json:"id"`
	Version int      `json:"version"`
	Status  string   `json:"status"`
	Error   string   `json:"error,omitempty"`
	Note    string   `json:"note,omitempty"`
	Held    *Refusal `json:"held,omitempty"`
	Drop    *Drop    `json:"drop,omitempty"`
}

// Commit makes the version a plan describes; it runs in the background.
func (c *Client) Commit(ctx context.Context, deployID string) (*Deploy, error) {
	var a struct {
		Deploy Deploy `json:"deploy"`
		Drop   *Drop  `json:"drop"`
	}
	if err := c.Do(ctx, http.MethodPost, deployPath(deployID)+"/commit", nil, "application/json", &a); err != nil {
		return nil, err
	}
	a.Deploy.Drop = a.Drop
	return &a.Deploy, nil
}

// Abandon closes an open plan.
func (c *Client) Abandon(ctx context.Context, deployID string) error {
	return c.Do(ctx, http.MethodDelete, deployPath(deployID), nil, "", nil)
}

// DeployStatus reads a version's state once.
func (c *Client) DeployStatus(ctx context.Context, deployID string) (*Deploy, error) {
	var d Deploy
	if err := c.Do(ctx, http.MethodGet, deployPath(deployID), nil, "", &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// WaitDeploy waits for a version to finish: any status but pending.
func (c *Client) WaitDeploy(ctx context.Context, deployID string) (*Deploy, error) {
	for {
		var d Deploy
		if err := c.Do(ctx, http.MethodGet, deployPath(deployID)+"?wait=30s", nil, "", &d); err != nil {
			return nil, err
		}
		if d.Status != "pending" {
			return &d, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Publish makes a version live; force replaces what was published since it was started.
func (c *Client) Publish(ctx context.Context, slug, deployID string, force bool) (*Drop, error) {
	path := dropPath(slug) + "/deploys/" + url.PathEscape(deployID) + "/publish"
	if force {
		path += "?force=true"
	}
	var d Drop
	if err := c.Do(ctx, http.MethodPost, path, nil, "application/json", &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// RefusalOf is the refusal a 409 "Live version moved on" carries, or nil.
func RefusalOf(err error) *Refusal {
	p, ok := err.(*Problem)
	if !ok || p.Status != http.StatusConflict {
		return nil
	}
	var r Refusal
	if !p.Field("live", &r.Live) {
		return nil
	}
	p.Field("root", &r.Root)
	p.Field("changed", &r.Changed)
	p.Field("yours", &r.Yours)
	p.Field("rootGone", &r.RootGone)
	return &r
}

// String is a version as a line names it.
func (d *Deploy) String() string { return fmt.Sprintf("v%d", d.Version) }
