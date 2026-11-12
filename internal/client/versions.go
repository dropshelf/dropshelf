package client

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"time"
)

// FileRef is one file of a version: its hash and size.
type FileRef struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// FileList is a version's files by path.
type FileList map[string]FileRef

// Person is who made a version.
type Person struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// Display is a person as a line names them.
func (p Person) Display() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Email
}

// LiveVersion is the live version a refusal names.
type LiveVersion struct {
	Deploy  string    `json:"deploy"`
	Version int       `json:"version"`
	By      string    `json:"by"`
	At      time.Time `json:"at"`
	Note    string    `json:"note,omitempty"`
}

// Change is one path published since a version was started.
type Change struct {
	Path   string `json:"path"`
	Change string `json:"change"`
}

// Refusal is a publish refused because something was published since (design 2026-11-11 6.6).
type Refusal struct {
	Live     LiveVersion `json:"live"`
	Root     string      `json:"root,omitempty"`
	Changed  []Change    `json:"changed"`
	Yours    []string    `json:"yours"`
	RootGone bool        `json:"rootGone,omitempty"`
}

// Version is one version of a drop as the versions list shows it.
type Version struct {
	ID          string     `json:"id"`
	Version     int        `json:"version"`
	Status      string     `json:"status"`
	Note        string     `json:"note,omitempty"`
	Base        string     `json:"base,omitempty"`
	Root        string     `json:"root,omitempty"`
	Publishable bool       `json:"publishable"`
	Live        bool       `json:"live"`
	Purged      bool       `json:"purged"`
	CreatedAt   time.Time  `json:"createdAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
	CreatedBy   Person     `json:"createdBy"`
	PreviewURL  string     `json:"previewUrl,omitempty"`
	FileCount   int        `json:"fileCount"`
	TotalBytes  int64      `json:"totalBytes"`
	Error       string     `json:"error,omitempty"`
	Held        *Refusal   `json:"held,omitempty"`
}

// Drop is a drop as the CLI needs it.
type Drop struct {
	Slug          string `json:"slug"`
	Type          string `json:"type"`
	URL           string `json:"url"`
	Name          string `json:"name,omitempty"`
	Visibility    string `json:"visibility"`
	Retention     string `json:"retention"`
	CurrentDeploy *struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	} `json:"currentDeploy,omitempty"`
}

func dropPath(slug string) string { return "/api/v1/drops/" + url.PathEscape(slug) }

// Drop reads one drop.
func (c *Client) Drop(ctx context.Context, slug string) (*Drop, error) {
	var d Drop
	if err := c.Do(ctx, http.MethodGet, dropPath(slug), nil, "", &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// Versions lists a drop's versions, newest first.
func (c *Client) Versions(ctx context.Context, slug string) ([]Version, error) {
	var page struct {
		Items []Version `json:"items"`
	}
	if err := c.Do(ctx, http.MethodGet, dropPath(slug)+"/deploys", nil, "", &page); err != nil {
		return nil, err
	}
	return page.Items, nil
}

// VersionFile is one file of a version as its listing shows it.
type VersionFile struct {
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"contentType"`
	Reserved    bool   `json:"reserved,omitempty"`
}

// VersionFileList lists a version's files with their content types.
func (c *Client) VersionFileList(ctx context.Context, slug, deployID string) ([]VersionFile, error) {
	var page struct {
		Items []VersionFile `json:"items"`
	}
	if err := c.Do(ctx, http.MethodGet, dropPath(slug)+"/deploys/"+url.PathEscape(deployID)+"/files", nil, "", &page); err != nil {
		return nil, err
	}
	return page.Items, nil
}

// VersionFiles is a version's file list.
func (c *Client) VersionFiles(ctx context.Context, slug, deployID string) (FileList, error) {
	items, err := c.VersionFileList(ctx, slug, deployID)
	if err != nil {
		return nil, err
	}
	out := make(FileList, len(items))
	for _, f := range items {
		out[f.Path] = FileRef{SHA256: f.SHA256, Size: f.Size}
	}
	return out, nil
}

// EscapePath escapes each segment of a version path for a URL.
func EscapePath(p string) string {
	out := ""
	for i, seg := range splitPath(p) {
		if i > 0 {
			out += "/"
		}
		out += url.PathEscape(seg)
	}
	return out
}

func splitPath(p string) []string {
	var segs []string
	start := 0
	for i := 0; i < len(p); i++ {
		if p[i] == '/' {
			segs = append(segs, p[start:i])
			start = i + 1
		}
	}
	return append(segs, p[start:])
}

// File reads one file of a version. The caller closes it.
func (c *Client) File(ctx context.Context, slug, deployID, path string) (io.ReadCloser, error) {
	return c.stream(ctx, dropPath(slug)+"/deploys/"+url.PathEscape(deployID)+"/files/"+EscapePath(path))
}

// Archive reads a whole version as a zip. The caller closes it.
func (c *Client) Archive(ctx context.Context, slug, deployID string) (io.ReadCloser, error) {
	return c.stream(ctx, dropPath(slug)+"/deploys/"+url.PathEscape(deployID)+"/archive")
}

func (c *Client) stream(ctx context.Context, path string) (io.ReadCloser, error) {
	res, err := c.Request(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		defer func() { _ = res.Body.Close() }()
		return nil, ProblemOf(res)
	}
	return res.Body, nil
}
