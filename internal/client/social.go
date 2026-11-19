package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// commentsPath is a drop's comments, or one comment by its id or number.
func commentsPath(slug string, ref ...string) string {
	p := dropPath(slug) + "/comments"
	for _, r := range ref {
		p += "/" + url.PathEscape(r)
	}
	return p
}

// Comments lists a drop's comments, newest activity first, each with its replies: the open change
// requests, or every comment when all is set. It reads every page.
func (c *Client) Comments(ctx context.Context, slug string, all bool) ([]Comment, error) {
	q := url.Values{"order": {"activity"}, "limit": {"200"}}
	if !all {
		q.Set("openChangeRequests", "true")
	}
	var out []Comment
	for {
		var page CommentPage
		if err := c.Do(ctx, http.MethodGet, commentsPath(slug)+"?"+q.Encode(), nil, "", &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if Val(page.NextCursor) == "" {
			return out, nil
		}
		q.Set("cursor", *page.NextCursor)
	}
}

// AddComment writes a top-level comment on a drop, a change request when changeRequest is set, and
// pinned to anchor when there is one.
func (c *Client) AddComment(ctx context.Context, slug, body string, changeRequest bool, anchor *Anchor) (*Comment, error) {
	in := CommentCreate{Body: body, Anchor: anchor}
	if changeRequest {
		in.ChangeRequest = &changeRequest
	}
	var out Comment
	err := c.JSON(ctx, http.MethodPost, commentsPath(slug), in, &out)
	return &out, err
}

// Reply answers a top-level comment, named by its id or its number on the drop.
func (c *Client) Reply(ctx context.Context, slug, parent, body string) (*Comment, error) {
	var out Comment
	err := c.JSON(ctx, http.MethodPost, commentsPath(slug), CommentCreate{Body: body, ParentID: &parent}, &out)
	return &out, err
}

// Resolve resolves a change request, or reopens it, named by its id or its number on the drop.
func (c *Client) Resolve(ctx context.Context, slug, ref string, reopen bool) (*Comment, error) {
	method := http.MethodPut
	if reopen {
		method = http.MethodDelete
	}
	var out Comment
	err := c.Do(ctx, method, commentsPath(slug, ref, "resolved"), nil, "", &out)
	return &out, err
}

// CommentRef is a comment number as the API takes it in place of an id.
func CommentRef(n int) string { return strconv.Itoa(n) }

// People lists who a drop is shared with, beside its owner.
func (c *Client) People(ctx context.Context, slug string) ([]Grant, error) {
	var page GrantPage
	if err := c.Do(ctx, http.MethodGet, dropPath(slug)+"/people", nil, "", &page); err != nil {
		return nil, err
	}
	return page.Items, nil
}

// AddPerson shares a drop with an address as viewer or editor, or changes the role it has. An empty
// role keeps the role of someone already there (a newcomer is a viewer).
func (c *Client) AddPerson(ctx context.Context, slug, email, role string) (*Grant, error) {
	body := GrantCreate{Email: email}
	if role != "" {
		body.Role = &role
	}
	var out Grant
	err := c.JSON(ctx, http.MethodPost, dropPath(slug)+"/people", body, &out)
	return &out, err
}

// RemovePerson stops sharing a drop with an address.
func (c *Client) RemovePerson(ctx context.Context, slug, email string) error {
	return c.Do(ctx, http.MethodDelete, dropPath(slug)+"/people/"+url.PathEscape(email), nil, "", nil)
}
