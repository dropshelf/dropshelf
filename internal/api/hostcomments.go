package api

import "net/http"

// CommentHandlers are the API's comment operations as plain handlers, for the drop host's comments
// widget (internal/serve). Each reads the drop from the request's "slug" path value and the caller from
// the request's principal, as the dashboard's routes do, so a comment written through the drop host
// passes every check one written through the dashboard passes: the drop's visibility, the length and
// character limits, the mention and reply rules, the notifications, and who may resolve or delete.
// The caller is whoever the drop host authenticated. The Origin check of the control plane does not
// run on this path, because the drop host enforces its own same-origin rule before it hands a request over.
type CommentHandlers struct {
	List, Add, Edit, Delete, Resolve, Reopen, React, Unreact http.HandlerFunc
}

// NewCommentHandlers builds them over the same dependencies api.New takes.
func NewCommentHandlers(d Deps) CommentHandlers {
	h := &handlers{Deps: d}
	return CommentHandlers{
		List: h.listComments, Add: h.addComment, Edit: h.editComment, Delete: h.deleteComment,
		Resolve: h.resolveComment, Reopen: h.reopenComment, React: h.addReaction, Unreact: h.removeReaction,
	}
}
