package serve

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

// ConnectorRunner runs a stored query: connector.Runtime, or a test's stand-in.
type ConnectorRunner interface {
	Run(ctx context.Context, req connector.RunRequest) (*connector.Answer, error)
}

func (p *Platform) runner() ConnectorRunner {
	if p.Runner != nil {
		return p.Runner
	}
	if p.Connectors != nil {
		return p.Connectors
	}
	return nil
}

// connect is GET /_dropshelf/connect/{source}/{query} (design section 9): one of the served
// version's queries, by name, if its approval lets this visitor run it, with the request's
// parameters and the visitor's own viewer parameters.
func (p *Platform) connect(w http.ResponseWriter, r *http.Request) {
	run := p.runner()
	if run == nil {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "")
		return
	}
	pr := platformRequestFrom(r.Context())
	ctx := r.Context()
	sourceName, name := r.PathValue("source"), r.PathValue("query")
	notFound := func() {
		WriteProblem(w, r, http.StatusNotFound, "No such query", fmt.Sprintf("This version of the drop has no query %s on source %s.", name, sourceName))
	}
	if pr.deployID == "" {
		notFound()
		return
	}
	q, err := p.Store.Connectors().DeployQuery(ctx, pr.deployID, name)
	if errors.Is(err, store.ErrNotFound) {
		notFound()
		return
	}
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}
	src, err := p.Store.Connectors().GetSource(ctx, q.SourceID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && src.Name != sourceName) {
		notFound()
		return
	}
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}

	// The approval now, never the one the version was deployed under (Review Focus 5).
	state := store.QueryPending
	reason := ""
	a, err := p.Store.Connectors().GetApproval(ctx, pr.drop.ID, src.ID, q.SQLHash)
	switch {
	case err == nil:
		state, reason = a.State, a.Reason
	case !errors.Is(err, store.ErrNotFound):
		p.storeFailure(w, r, err)
		return
	}
	manager := pr.preview && pr.editor
	switch state {
	case store.QueryApproved:
	case store.QueryPending:
		if !manager {
			WriteProblem(w, r, http.StatusForbidden, "Waiting for approval",
				fmt.Sprintf("Query %s is waiting for approval by an admin, so it cannot show data yet.", name))
			return
		}
	case store.QueryDenied:
		detail := fmt.Sprintf("An admin denied query %s.", name)
		if reason != "" {
			detail += " " + reason
		}
		WriteProblem(w, r, http.StatusForbidden, "Query denied", detail)
		return
	default:
		// Why names a grant and tables, which are the drop's managers' to read; a viewer learns only
		// that it is blocked (grants addendum 6).
		detail := fmt.Sprintf("Query %s is blocked since its source's access changed.", name)
		if manager && reason != "" {
			detail += " It " + reason + "."
		}
		WriteProblem(w, r, http.StatusForbidden, "Query blocked", detail)
		return
	}

	d, ok := connector.LookupDriver(src.Driver)
	if !ok {
		p.connectFailure(w, r, manager, fmt.Errorf("no driver %q in this build", src.Driver))
		return
	}
	prepared, err := connector.PreparedFrom(q, d.Bind())
	if err != nil {
		p.connectFailure(w, r, manager, err)
		return
	}
	now := p.Now()
	args, err := connector.ParseArgs(prepared, r.URL.Query(), now)
	var pe *connector.ParamError
	if errors.As(err, &pe) {
		WriteProblem(w, r, http.StatusBadRequest, "Bad parameter", pe.Error())
		return
	}
	if err != nil {
		p.connectFailure(w, r, manager, err)
		return
	}
	// Viewer parameters come from the member's row: a visitor's cookie names the member and nothing
	// else of them.
	viewer := connector.Viewer{UserID: pr.principal.UserID, Email: pr.principal.Email}
	if len(prepared.ViewerParams) > 0 && pr.principal.UserID != "" {
		u, err := p.Users.Get(ctx, pr.principal.UserID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			p.storeFailure(w, r, err)
			return
		}
		if u != nil {
			viewer.Email, viewer.User = u.Email, u
		}
	}
	args = connector.FillViewer(prepared, args, viewer, d.Bind())

	cacheFor := src.CacheDefault
	if q.Cache != nil {
		cacheFor = *q.Cache
	}
	cacheFor = max(cacheFor, src.CacheMin)
	ans, err := run.Run(ctx, connector.RunRequest{Source: src, Query: q, DropID: pr.drop.ID, Args: args, ViewerID: pr.principal.UserID,
		CacheFor: cacheFor, Manager: manager, Info: connector.RunInfo{DropSlug: pr.drop.Slug, Query: name}})
	if err != nil {
		p.runFailure(w, r, manager, name, src, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	body := ans.Body
	_, _ = w.Write(body[:len(body)-1])
	_, _ = fmt.Fprintf(w, `,"fetchedAt":%q,"cachedUntil":%q}`, ans.FetchedAt.UTC().Format(time.RFC3339Nano), ans.CachedUntil.UTC().Format(time.RFC3339Nano))
}

// runFailure answers a failed run (design section 9): the database's own words only to a manager
// on a preview address, since they can name tables and columns.
func (p *Platform) runFailure(w http.ResponseWriter, r *http.Request, manager bool, name string, src *store.ConnectorSource, err error) {
	var limited *connector.RateLimitError
	var se *connector.SourceError
	switch {
	case errors.As(err, &limited):
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limited.RetryAfter.Seconds()))))
		WriteProblem(w, r, http.StatusTooManyRequests, "Too many queries", "This drop ran more queries than it may in a minute. Try again shortly.")
	case errors.Is(err, connector.ErrBusy):
		w.Header().Set("Retry-After", strconv.Itoa(int(connector.BusyRetryAfter.Seconds())))
		WriteProblem(w, r, http.StatusServiceUnavailable, "Source busy", fmt.Sprintf("Source %s is answering as many queries as it may. Try again shortly.", src.Name))
	case errors.Is(err, connector.ErrTimeout):
		WriteProblem(w, r, http.StatusGatewayTimeout, "Query timed out", fmt.Sprintf("Query %s ran longer than source %s allows (%s).", name, src.Name, src.Timeout))
	case errors.Is(err, connector.ErrTooManyRows):
		WriteProblem(w, r, http.StatusUnprocessableEntity, "Too many rows",
			fmt.Sprintf("Query %s returned more than %d rows; aggregate it or add a LIMIT.", name, src.MaxRows))
	case errors.Is(err, connector.ErrTooLarge):
		WriteProblem(w, r, http.StatusUnprocessableEntity, "Answer too large",
			fmt.Sprintf("Query %s's answer is larger than %d bytes; aggregate it or add a LIMIT.", name, src.MaxBytes))
	case errors.As(err, &se):
		detail := fmt.Sprintf("Source %s could not answer query %s.", src.Name, name)
		if manager {
			detail += " The database said: " + se.Msg
		}
		WriteProblem(w, r, http.StatusBadGateway, "Source failed", detail)
	default:
		p.connectFailure(w, r, manager, err)
	}
}

func (p *Platform) connectFailure(w http.ResponseWriter, r *http.Request, manager bool, err error) {
	p.Log.Error("connector run failed", "path", r.URL.Path, "error", err)
	detail := "The query could not be run."
	if manager {
		detail += " " + err.Error()
	}
	WriteProblem(w, r, http.StatusBadGateway, "Source failed", detail)
}
