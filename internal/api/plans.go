package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"time"

	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Making a version from changes (design 2026-11-11 section 6.3): plan, send, commit, and abandon.

// maxPlanBody bounds a plan's JSON: 5 MB of content, base64 encoded, and the file list beside it.
const maxPlanBody = 8 << 20

// PlanFileBody is one changed path in a plan: its content inline (encoding utf8, the default, or
// base64), or its sha256 and size for bytes sent after the plan. A JSON null removes the path.
type PlanFileBody struct {
	Content  *string `json:"content,omitempty"`
	Encoding string  `json:"encoding,omitempty"`
	SHA256   string  `json:"sha256,omitempty"`
	Size     int64   `json:"size,omitempty"`
}

// PlanBody is a plan. Type, Slug, Name, Visibility and Retention apply to a new drop only.
type PlanBody struct {
	Type       string                   `json:"type,omitempty"`
	Slug       string                   `json:"slug,omitempty"`
	Name       *string                  `json:"name,omitempty"`
	Visibility string                   `json:"visibility,omitempty"`
	Retention  string                   `json:"retention,omitempty"`
	Base       string                   `json:"base,omitempty"`
	Note       string                   `json:"note,omitempty"`
	Publish    *bool                    `json:"publish,omitempty"`
	Changes    map[string]*PlanFileBody `json:"changes"`
}

// PlanRepr is an open plan: the planned deploy, its drop, the paths to send, and when it expires.
type PlanRepr struct {
	Deploy    string    `json:"deploy"`
	Slug      string    `json:"slug"`
	Need      []string  `json:"need"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// isJSON says the request body is declared as JSON, which makes a write to a drop a plan.
func isJSON(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

// planDrop plans a version of drop, or of a new drop when drop is nil.
func (h *handlers) planDrop(w http.ResponseWriter, r *http.Request, drop *store.Drop) {
	// Up to 5 MB of content comes inline, which takes a slow link longer than the default deadline.
	h.uploadDeadlines(w)
	var body PlanBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPlanBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			w.Header().Set("Connection", "close")
			WriteProblem(w, r, http.StatusRequestEntityTooLarge, "Plan too large", "Send at most 5 MB of content inline; give larger files by sha256 and size and send them after the plan.")
			return
		}
		var ne net.Error
		if errors.As(err, &ne) {
			// The body stopped arriving: the reason is the connection's, and names its addresses.
			w.Header().Set("Connection", "close")
			WriteProblem(w, r, http.StatusBadRequest, "Invalid plan", "The plan's body did not arrive whole.")
			return
		}
		WriteProblem(w, r, http.StatusBadRequest, "Invalid plan", "The body is not a plan: "+err.Error())
		return
	}
	p := principal(r)
	req := deploy.PlanRequest{Principal: p, Drop: drop, Base: body.Base, Note: body.Note, Source: clientSource(r, p), Publish: body.Publish,
		Changes: make(map[string]deploy.PlanChange, len(body.Changes))}
	if drop == nil {
		req.Type, req.Slug, req.Visibility, req.Retention = body.Type, body.Slug, body.Visibility, body.Retention
		if body.Name != nil {
			name, detail := checkText("name", *body.Name, nameLimit)
			if detail != "" {
				WriteProblem(w, r, http.StatusBadRequest, "Invalid name", detail)
				return
			}
			req.Name = &name
		}
	} else {
		req.Type = body.Type
	}
	for path, c := range body.Changes {
		change, detail := planChange(path, c)
		if detail != "" {
			WriteProblem(w, r, http.StatusBadRequest, "Invalid change", detail)
			return
		}
		req.Changes[path] = change
	}
	res, err := h.Deploys.Plan(r.Context(), req)
	if err != nil {
		h.writePlanError(w, r, drop, err)
		return
	}
	if res.Unchanged {
		writeJSON(w, http.StatusOK, map[string]any{"unchanged": true})
		return
	}
	need := res.Need
	if need == nil {
		need = []string{}
	}
	if drop == nil {
		h.changed(res.Drop.Slug)
	}
	writeJSON(w, http.StatusCreated, PlanRepr{Deploy: res.Deploy.ID, Slug: res.Drop.Slug, Need: need, ExpiresAt: res.ExpiresAt})
}

// planChange turns one wire change into the service's.
func planChange(path string, c *PlanFileBody) (deploy.PlanChange, string) {
	if c == nil {
		return deploy.PlanChange{Remove: true}, ""
	}
	out := deploy.PlanChange{SHA256: c.SHA256, Size: c.Size}
	if c.Content == nil {
		if c.Encoding != "" {
			return out, fmt.Sprintf("%q gives an encoding but no content.", path)
		}
		return out, ""
	}
	switch c.Encoding {
	case "", "utf8":
		out.Content = []byte(*c.Content)
	case "base64":
		b, err := base64.StdEncoding.DecodeString(*c.Content)
		if err != nil {
			return out, fmt.Sprintf("The content of %q is not valid base64.", path)
		}
		out.Content = b
	default:
		return out, fmt.Sprintf("The encoding of %q must be utf8 or base64.", path)
	}
	return out, ""
}

// writePlanError answers a refused plan. A base whose files are gone carries the live version, so
// the writer knows what to build on instead.
func (h *handlers) writePlanError(w http.ResponseWriter, r *http.Request, drop *store.Drop, err error) {
	if errors.Is(err, deploy.ErrBaseGone) && drop != nil {
		extra := map[string]any{"baseGone": true}
		if fresh, ferr := h.Store.Drops().Get(r.Context(), drop.ID); ferr == nil && fresh.CurrentDeployID != nil {
			if live, lerr := h.Store.Deploys().Get(r.Context(), *fresh.CurrentDeployID); lerr == nil {
				at := live.CreatedAt
				if live.FinishedAt != nil {
					at = *live.FinishedAt
				}
				extra["live"] = LiveVersionRepr{Deploy: live.ID, Version: live.Version, By: live.CreatedBy, At: at, Note: live.Note}
			}
		}
		status, title, detail := MapError(err)
		WriteProblemWith(w, r, status, title, detail, extra)
		return
	}
	h.writeDeployError(w, r, err)
}

// sendPlanFile takes one needed file's bytes.
func (h *handlers) sendPlanFile(w http.ResponseWriter, r *http.Request) {
	h.uploadDeadlines(w)
	p := principal(r)
	body := http.MaxBytesReader(w, r.Body, h.Deploys.Limits.MaxFileBytes+1)
	if err := h.Deploys.Receive(r.Context(), p, r.PathValue("id"), r.PathValue("path"), body, r.ContentLength); err != nil {
		h.writeDeployError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// sendPlanFiles takes the needed files as one zip of just those paths.
func (h *handlers) sendPlanFiles(w http.ResponseWriter, r *http.Request) {
	if !h.requireZip(w, r) {
		return
	}
	h.uploadDeadlines(w)
	p := principal(r)
	if err := h.Deploys.ReceiveZip(r.Context(), p, r.PathValue("id"), http.MaxBytesReader(w, r.Body, h.MaxZipBytes), r.ContentLength); err != nil {
		h.writeDeployError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// commitPlan makes the version: 202 with the redeploy answer's shape, and the version's event.
func (h *handlers) commitPlan(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	res, err := h.Deploys.Commit(r.Context(), p, r.PathValue("id"))
	var need *deploy.NeedError
	if errors.As(err, &need) {
		WriteProblemWith(w, r, http.StatusConflict, "Files needed", "Send these files and commit again.", map[string]any{"need": need.Paths})
		return
	}
	if err != nil {
		h.writeDeployError(w, r, err)
		return
	}
	detail := withNote(map[string]any{"deploy": res.Deploy.ID, "version": res.Deploy.Version, "via": "changes", "sent": res.Sent, "copied": res.Copied}, res.Deploy.Note)
	if res.Deploy.BaseID != nil {
		detail["base"] = *res.Deploy.BaseID
		if root, err := h.Store.Deploys().Root(r.Context(), *res.Deploy.BaseID); err == nil && root != nil {
			detail["root"] = root.ID
		}
	}
	h.changed(res.Drop.Slug)
	h.dropEvent(r, eventForUpload(!res.Deploy.PublishWanted, res.New), res.Drop, res.Drop.Slug, detail)
	b := h.repr(r)
	writeJSON(w, http.StatusAccepted, map[string]any{"deploy": deployRepr(res.Deploy), "drop": b.drop(r.Context(), res.Drop), "queries": queryStates(nil)})
}

// abandonPlan closes an open plan at once.
func (h *handlers) abandonPlan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.Deploys.Abandon(r.Context(), principal(r), id); err != nil {
		h.writeDeployError(w, r, err)
		return
	}
	if d, err := h.Store.Deploys().Get(r.Context(), id); err == nil {
		if drop, err := h.Store.Drops().Get(r.Context(), d.DropID); err == nil {
			h.dropEvent(r, "drop.plan.abandon", drop, drop.Slug, map[string]any{"deploy": id})
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// uploadDeadlines gives a send the upload's time, as the zip routes have, rather than the default
// body deadline: a large file on a slow link takes longer than it. Socket deadlines are the wall
// clock's, never h.Now's.
func (h *handlers) uploadDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(h.UploadTimeout))
	_ = rc.SetWriteDeadline(time.Now().Add(h.UploadTimeout))
}
