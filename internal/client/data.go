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
	"time"
)

// A drop's documents (design 2026-10-04, drop data migration) and uploaded assets.

// CollectionStat is one collection's usage.
type CollectionStat struct {
	Name  string `json:"name"`
	Docs  int    `json:"docs"`
	Bytes int64  `json:"bytes"`
}

// DropDB is a drop's database usage against its limits.
type DropDB struct {
	Docs        int              `json:"docs"`
	Bytes       int64            `json:"bytes"`
	Limits      map[string]any   `json:"limits"`
	Collections []CollectionStat `json:"collections"`
}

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

// DocPage is a page of documents.
type DocPage struct {
	Items      []json.RawMessage `json:"items"`
	NextCursor string            `json:"nextCursor"`
}

// Docs reads a page of a collection: where filters as field:op:value, an order, a limit and a cursor.
func (c *Client) Docs(ctx context.Context, slug, coll string, where []string, orderBy string, desc bool, limit int, cursor string) (*DocPage, error) {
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
	var p DocPage
	if err := c.Do(ctx, http.MethodGet, path, nil, "", &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Export streams a collection as JSON Lines. The caller closes it.
func (c *Client) Export(ctx context.Context, slug, coll string) (io.ReadCloser, error) {
	return c.stream(ctx, collPath(slug, coll)+"/export")
}

// ImportReport is what an import answers, applied or not.
type ImportReport struct {
	DryRun         bool              `json:"dryRun"`
	Applied        bool              `json:"applied"`
	Created        int               `json:"created"`
	Recreated      int               `json:"recreated"`
	Replaced       int               `json:"replaced"`
	Unchanged      int               `json:"unchanged"`
	AuthoredByYou  int               `json:"authoredByYou"`
	Conflicts      []json.RawMessage `json:"conflicts"`
	ConflictsTotal int               `json:"conflictsTotal"`
	Errors         []struct {
		Line   int    `json:"line"`
		Reason string `json:"reason"`
	} `json:"errors"`
	ErrorsTotal int    `json:"errorsTotal"`
	Quota       string `json:"quota,omitempty"`
	// Status is the HTTP status the report came with: 200, 409, 422 or 507.
	Status int `json:"-"`
}

// Import sends JSON Lines into a collection; a 409, 422 or 507 report is answered, not an error.
func (c *Client) Import(ctx context.Context, slug, coll string, body []byte, dryRun, force bool) (*ImportReport, error) {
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
		var r ImportReport
		b, _ := io.ReadAll(res.Body)
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, ProblemOf(&http.Response{StatusCode: res.StatusCode, Body: io.NopCloser(bytes.NewReader(b))})
		}
		r.Status = res.StatusCode
		return &r, nil
	}
	return nil, ProblemOf(res)
}

// DeleteReport is what a delete answers.
type DeleteReport struct {
	Deleted   int               `json:"deleted"`
	Missing   []string          `json:"missing"`
	Conflicts []json.RawMessage `json:"conflicts"`
	Status    int               `json:"-"`
}

// DocRef is a document named with the rev it was read with.
type DocRef struct {
	ID  string `json:"id"`
	Rev int64  `json:"rev,omitempty"`
}

// DeleteDocs deletes documents by id, or with the revs they were read with; a 409 report is answered.
func (c *Client) DeleteDocs(ctx context.Context, slug, coll string, ids []string, docs []DocRef, force bool) (*DeleteReport, error) {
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
		var r DeleteReport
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

// Asset is one uploaded asset of a drop.
type Asset struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Size      int64     `json:"size"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// AssetUsage is a drop's assets against its caps.
type AssetUsage struct {
	UsedBytes    int64 `json:"usedBytes"`
	MaxBytes     int64 `json:"maxBytes"`
	MaxFileBytes int64 `json:"maxFileBytes"`
}

// Assets lists every uploaded asset of a drop, page after page, and its usage.
func (c *Client) Assets(ctx context.Context, slug string) ([]Asset, *AssetUsage, error) {
	var all []Asset
	var usage *AssetUsage
	after := ""
	for {
		path := dropPath(slug) + "/assets?limit=100"
		if after != "" {
			path += "&after=" + url.QueryEscape(after)
		}
		var page struct {
			Items []Asset     `json:"items"`
			Next  *string     `json:"next"`
			Usage *AssetUsage `json:"usage"`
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
