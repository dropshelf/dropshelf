package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// A drop's documents (design 2026-10-04, drop data migration) and uploaded assets.

func dbPath(slug string) string { return dropPath(slug) + "/db" }

func collPath(slug, coll string) string { return dbPath(slug) + "/" + url.PathEscape(coll) }

// DB reads a drop's database usage.
func (c *Client) DB(ctx context.Context, slug string) (*DropDB, error) {
	var d DropDB
	if err := c.Do(ctx, http.MethodGet, dbPath(slug), nil, "", &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// Docs reads a page of a collection: where filters as field:op:value, an order, a limit and a cursor.
func (c *Client) Docs(ctx context.Context, slug, coll string, where []string, orderBy string, desc bool, limit int, cursor string) (*DocumentPage, error) {
	q := url.Values{}
	for _, w := range where {
		q.Add("where", w)
	}
	if orderBy != "" {
		q.Set("orderBy", orderBy)
	}
	if desc {
		q.Set("order", "desc")
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	path := collPath(slug, coll) + "/docs"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var p DocumentPage
	if err := c.Do(ctx, http.MethodGet, path, nil, "", &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Export streams a collection as JSON Lines. The caller closes it.
func (c *Client) Export(ctx context.Context, slug, coll string) (io.ReadCloser, error) {
	return c.stream(ctx, collPath(slug, coll)+"/export")
}

// Import sends JSON Lines into a collection; a 409, 422 or 507 report is answered, not an error.
func (c *Client) Import(ctx context.Context, slug, coll string, body []byte, dryRun, force bool) (*ImportResult, error) {
	q := url.Values{}
	if dryRun {
		q.Set("dryRun", "true")
	}
	if force {
		q.Set("force", "true")
	}
	path := collPath(slug, coll) + "/import"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	res, err := c.request(ctx, http.MethodPost, path, bytes.NewReader(body), "application/x-ndjson", int64(len(body)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusInsufficientStorage:
		var r ImportResult
		b, _ := io.ReadAll(res.Body)
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, ProblemOf(&http.Response{StatusCode: res.StatusCode, Body: io.NopCloser(bytes.NewReader(b))})
		}
		r.Status = res.StatusCode
		return &r, nil
	}
	return nil, ProblemOf(res)
}

// DeleteDocs deletes documents by id, or with the revs they were read with; a 409 report is answered.
func (c *Client) DeleteDocs(ctx context.Context, slug, coll string, ids []string, docs []DeleteDocumentsDocuments, force bool) (*DeleteResult, error) {
	body := map[string]any{}
	if docs != nil {
		body["documents"] = docs
	} else {
		body["ids"] = ids
	}
	b, _ := json.Marshal(body)
	path := collPath(slug, coll) + "/docs"
	if force {
		path += "?force=true"
	}
	res, err := c.request(ctx, http.MethodDelete, path, bytes.NewReader(b), "application/json", int64(len(b)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusOK || res.StatusCode == http.StatusConflict {
		var r DeleteResult
		if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
			return nil, err
		}
		r.Status = res.StatusCode
		return &r, nil
	}
	return nil, ProblemOf(res)
}

// Wipe deletes every document of a collection.
func (c *Client) Wipe(ctx context.Context, slug, coll string) error {
	return c.Do(ctx, http.MethodDelete, collPath(slug, coll), nil, "", nil)
}

// SetShared shares a collection, so anyone who can open the drop may change and delete its
// documents, or takes that back.
func (c *Client) SetShared(ctx context.Context, slug, coll string, shared bool) error {
	method := http.MethodPut
	if !shared {
		method = http.MethodDelete
	}
	return c.Do(ctx, method, collPath(slug, coll)+"/shared", nil, "", nil)
}

// Assets lists every uploaded asset of a drop, page after page, and its usage.
func (c *Client) Assets(ctx context.Context, slug string) ([]DropAsset, *DropAssetPageUsage, error) {
	var all []DropAsset
	var usage *DropAssetPageUsage
	after := ""
	for {
		path := dropPath(slug) + "/assets?limit=100"
		if after != "" {
			path += "&after=" + url.QueryEscape(after)
		}
		var page struct {
			Items []DropAsset         `json:"items"`
			Next  *string             `json:"next"`
			Usage *DropAssetPageUsage `json:"usage"`
		}
		if err := c.Do(ctx, http.MethodGet, path, nil, "", &page); err != nil {
			return nil, nil, err
		}
		all = append(all, page.Items...)
		usage = page.Usage
		if page.Next == nil || *page.Next == "" {
			return all, usage, nil
		}
		after = *page.Next
	}
}

// DeleteAsset deletes one uploaded asset.
func (c *Client) DeleteAsset(ctx context.Context, slug, id string) error {
	return c.Do(ctx, http.MethodDelete, dropPath(slug)+"/assets/"+url.PathEscape(id), nil, "", nil)
}

// AssetBytes reads an asset from the drop's own host, dropURL plus the asset's relative url, with
// the client's token. The caller closes it.
func (c *Client) AssetBytes(ctx context.Context, dropURL, assetURL string) (io.ReadCloser, error) {
	base, err := url.Parse(dropURL)
	if err != nil {
		return nil, err
	}
	ref, err := url.Parse(assetURL)
	if err != nil {
		return nil, err
	}
	// Only a path under the drop's assets, so the token goes to nothing else the drop serves.
	if ref.IsAbs() || ref.Host != "" || !strings.HasPrefix(ref.Path, "/_dropshelf/assets/") || path.Clean(ref.Path) != ref.Path {
		return nil, fmt.Errorf("the asset's address %q is not under the drop's /_dropshelf/assets/", assetURL)
	}
	u := base.ResolveReference(ref)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Token != nil {
		tok, err := c.Token(ctx)
		if err != nil {
			return nil, err
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	// A redirect is not followed: it could carry the token somewhere else.
	hc := *c.http()
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		_ = res.Body.Close()
		return nil, fmt.Errorf("the drop's host answered %s for the asset; a redirect is not followed", res.Status)
	}
	if res.StatusCode != http.StatusOK {
		defer func() { _ = res.Body.Close() }()
		return nil, ProblemOf(res)
	}
	return res.Body, nil
}

// DropRequest sends one request to a drop's own host, dropURL, with the client's token: a page of
// the drop, or a route under /_dropshelf/, as the signed-in member. reqPath is a path on that host
// and nothing else, and a redirect is not followed, so the token goes nowhere but the drop's host.
// size is the body's length, or -1. The response comes back whatever its status; the caller closes it.
func (c *Client) DropRequest(ctx context.Context, dropURL, method, reqPath string, body io.Reader, size int64, header http.Header) (*http.Response, error) {
	base, err := url.Parse(dropURL)
	if err != nil {
		return nil, err
	}
	ref, err := url.Parse(reqPath)
	if err != nil || ref.IsAbs() || ref.Host != "" || !strings.HasPrefix(reqPath, "/") || strings.HasPrefix(reqPath, "//") || strings.Contains(reqPath, "\\") {
		return nil, fmt.Errorf("%q is not a path on the drop's own address: give one that starts with /", reqPath)
	}
	req, err := http.NewRequestWithContext(ctx, method, base.ResolveReference(ref).String(), body)
	if err != nil {
		return nil, err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	tok := ""
	if c.Token != nil {
		if tok, err = c.Token(ctx); err != nil {
			return nil, err
		}
	}
	if tok == "" {
		// Without a sign-in the drop's host would answer its sign-in page, never the drop.
		return nil, ErrNotSignedIn
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	hc := *c.http()
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return hc.Do(req)
}
