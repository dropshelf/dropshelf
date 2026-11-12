package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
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
