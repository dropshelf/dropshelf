package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

// FileRef is one file of a version: its hash and size.
type FileRef struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// FileList is a version's files by path.
type FileList map[string]FileRef

func dropPath(slug string) string { return "/api/v1/drops/" + url.PathEscape(slug) }

// Drop reads one drop.
func (c *Client) Drop(ctx context.Context, slug string) (*Drop, error) {
	var d Drop
	if err := c.Do(ctx, http.MethodGet, dropPath(slug), nil, "", &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// BrowserLink asks for a one-time link that signs a browser in to the drop: at version's preview when
// version is not 0, landing on path when it is not empty.
func (c *Client) BrowserLink(ctx context.Context, slug string, version int, path string) (*BrowserLink, error) {
	var in BrowserLinkCreate
	if version != 0 {
		in.Version = &version
	}
	if path != "" {
		in.Path = &path
	}
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var l BrowserLink
	if err := c.Do(ctx, http.MethodPost, dropPath(slug)+"/browser-links", bytes.NewReader(body), "application/json", &l); err != nil {
		return nil, err
	}
	return &l, nil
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

// VersionFileList lists a version's files with their content types.
func (c *Client) VersionFileList(ctx context.Context, slug, deployID string) ([]VersionFile, error) {
	var page struct {
		Items []VersionFile `json:"items"`
	}
	if err := c.Do(ctx, http.MethodGet, dropPath(slug)+"/deploys/"+url.PathEscape(deployID)+"/files", nil, "", &page); err != nil {
		return nil, err
	}
	// A path is written into a folder later, so one that could leave it is refused here, whatever
	// the instance answered.
	for _, f := range page.Items {
		if !SafePath(f.Path) {
			return nil, fmt.Errorf("the instance listed a path that would leave the folder: %q", f.Path)
		}
	}
	return page.Items, nil
}

// SafePath says a version path stays inside a folder: relative, forward slashes, no . or ..
// segments, no backslash, colon or control character.
func SafePath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\:") || !filepath.IsLocal(p) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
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

// Drops lists the caller's drops, or every drop they may see with all.
func (c *Client) Drops(ctx context.Context, all bool) ([]Drop, error) {
	path := "/api/v1/drops?limit=100"
	if all {
		path += "&all=true"
	}
	var out []Drop
	for {
		var page struct {
			Items      []Drop `json:"items"`
			NextCursor string `json:"nextCursor"`
		}
		if err := c.Do(ctx, http.MethodGet, path, nil, "", &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == "" {
			return out, nil
		}
		path = "/api/v1/drops?limit=100&cursor=" + url.QueryEscape(page.NextCursor)
		if all {
			path += "&all=true"
		}
	}
}

// PatchDrop changes a drop's fields: slug, name, description, visibility, retention.
func (c *Client) PatchDrop(ctx context.Context, slug string, fields map[string]string) (*Drop, error) {
	var d Drop
	if err := c.JSON(ctx, http.MethodPatch, dropPath(slug), fields, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// DeleteDrop deletes a drop.
func (c *Client) DeleteDrop(ctx context.Context, slug string) error {
	return c.Do(ctx, http.MethodDelete, dropPath(slug), nil, "", nil)
}

// SlugSuggestions is free alternatives to a taken name.
func (c *Client) SlugSuggestions(ctx context.Context, slug string) ([]string, error) {
	var a struct {
		Suggestions []string `json:"suggestions"`
	}
	if err := c.Do(ctx, http.MethodGet, "/api/v1/slugs/"+url.PathEscape(slug), nil, "", &a); err != nil {
		return nil, err
	}
	return a.Suggestions, nil
}

// Types lists the instance's drop types.
func (c *Client) Types(ctx context.Context) ([]Type, error) {
	var page struct {
		Items []Type `json:"items"`
	}
	if err := c.Do(ctx, http.MethodGet, "/api/v1/types", nil, "", &page); err != nil {
		return nil, err
	}
	return page.Items, nil
}

// Guide reads a type's guide, Markdown.
func (c *Client) Guide(ctx context.Context, typ string) (string, error) {
	rc, err := c.stream(ctx, "/api/v1/types/"+url.PathEscape(typ)+"/guide")
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	return string(b), err
}

// PlatformGuide reads the instance's platform guide, Markdown: what a drop's page can call.
func (c *Client) PlatformGuide(ctx context.Context) (string, error) {
	rc, err := c.stream(ctx, "/docs/platform.md")
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	return string(b), err
}
