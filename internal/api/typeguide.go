package api

import (
	"bytes"
	"fmt"
	"net/http"
)

// A guide per drop type (design 2026-11-11 section 8.1): what the type is, its folder, what is
// checked, how to make and publish a version, and what a version covers. Public, as /docs/agents.md
// is: it describes the instance, not any member's data. A new type adds a guide file and a row
// below; nothing in the CLI, the routes or the MCP tools changes.

// TypeRepr is one drop type the instance accepts, and where its guide is.
type TypeRepr struct {
	Type    string `json:"type"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Guide   string `json:"guide"`
}

// typeGuides is every type with a guide, in the order they are listed.
var typeGuides = []TypeRepr{
	{Type: "site", Title: "Site", Summary: "A static website: an index.html and the files it uses.", Guide: "/api/v1/types/site/guide"},
}

// TypeGuides is every type with a guide.
func TypeGuides() []TypeRepr { return append([]TypeRepr(nil), typeGuides...) }

// TypeGuide renders a type's guide for this instance: its marked paragraph becomes the instance's
// own limits and kept history. An unknown type is an error. This is the guide for work with the
// CLI or the HTTP API, the one the route serves.
func TypeGuide(typ string, inst InstanceRepr) ([]byte, error) {
	return typeGuide(typ, ".md", inst)
}

// TypeGuideMCP is the same type's guide for work with the MCP tools: the same rules, with every
// step in tools. A guide is mostly steps, so each reader has a file of its own
// (TestEachReadersGuideSpeaksItsOwnWay).
func TypeGuideMCP(typ string, inst InstanceRepr) ([]byte, error) {
	return typeGuide(typ, ".mcp.md", inst)
}

func typeGuide(typ, ext string, inst InstanceRepr) ([]byte, error) {
	known := false
	for _, t := range typeGuides {
		known = known || t.Type == typ
	}
	if !known {
		return nil, fmt.Errorf("api: no guide for type %q", typ)
	}
	b, err := docsFS.ReadFile("docs/types/" + typ + ext)
	if err != nil {
		return nil, err
	}
	start := bytes.Index(b, []byte(guideMarkerOpen))
	end := bytes.Index(b, []byte(guideMarkerClose))
	if start < 0 || end < start {
		return nil, fmt.Errorf("api: the %s guide has no instance block", typ)
	}
	end += len(guideMarkerClose)
	l, d := inst.Limits, inst.Deploy
	para := fmt.Sprintf("On this instance a version holds at most %d files, each at most %s and %s in all; a zip is at most %s. Each drop keeps the live version, the last %d versions that were live before it, and its newest %d drafts; older ones are pruned.",
		l.MaxFiles, humanBytes(l.MaxFileBytes), humanBytes(l.MaxTotalBytes), humanBytes(l.MaxZipBytes), d.KeepHistory, d.KeepDrafts)
	switch p := inst.Platform; {
	case p.DB.Enabled && p.Assets.Enabled:
		para += " The drop database and uploaded assets are enabled."
	case p.DB.Enabled:
		para += " The drop database is enabled; uploaded assets are not, so skip the assets steps below."
	case p.Assets.Enabled:
		para += " Uploaded assets are enabled; the drop database is not, so skip the db steps below."
	default:
		para += " Neither the drop database nor uploaded assets are enabled, so a version is all a drop holds and the back-up section does not apply."
	}
	out := append([]byte{}, b[:start]...)
	out = append(out, para...)
	return append(out, b[end:]...), nil
}

func (h *handlers) listTypes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, PageRepr[TypeRepr]{Items: typeGuides})
}

func (h *handlers) getTypeGuide(w http.ResponseWriter, r *http.Request) {
	b, err := TypeGuide(r.PathValue("type"), h.Instance)
	if err != nil {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "There is no guide for that type; GET /api/v1/types lists them.")
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, _ = w.Write(b)
}
