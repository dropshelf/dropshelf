package clitest

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"
)

// Bob is a second member, signed in with pat-bob.
var Bob = Member{ID: "U2", Email: "bob@example.com", Name: "Bob"}

// Version is one version of a fake drop.
type Version struct {
	ID     string
	Number int
	Status string // ready, live, superseded, failed, planned, pending
	Base   string
	By     Member
	Note   string
	Files  map[string][]byte
	At     time.Time
	HeldBy string
	// Purged says the version's files are no longer kept.
	Purged bool
}

// Drop is a fake drop.
type Drop struct {
	Slug, Type                    string
	Name, Description, Visibility string
	Owner                         Member
	Editors                       map[string]bool // member ids
	Versions                      []*Version      // oldest first
	Live                          string
}

// Now is the fake's clock.
var Now = time.Date(2026, 11, 12, 8, 0, 0, 0, time.UTC)

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func bytesOf(files map[string]string) map[string][]byte {
	out := map[string][]byte{}
	for p, s := range files {
		out[p] = []byte(s)
	}
	return out
}

// AddDrop makes a drop owned by owner whose first version, with files, is live.
func (s *Server) AddDrop(slug string, owner Member, files map[string]string) (*Drop, *Version) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drops == nil {
		s.drops = map[string]*Drop{}
	}
	d := &Drop{Slug: slug, Type: "site", Owner: owner, Editors: map[string]bool{}}
	s.drops[slug] = d
	v := s.addVersionLocked(d, "", owner, "", bytesOf(files))
	v.Status, d.Live = "live", v.ID
	return d, v
}

// AddVersion adds a finished version of slug built on base, live or a draft.
func (s *Server) AddVersion(slug, base string, by Member, note string, files map[string]string, live bool) *Version {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.drops[slug]
	v := s.addVersionLocked(d, base, by, note, bytesOf(files))
	if live {
		s.goLiveLocked(d, v)
	}
	return v
}

// Publish makes a version of slug live, as a person would, with no check.
func (s *Server) Publish(slug, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.drops[slug]
	s.goLiveLocked(d, d.version(id))
}

// Purge marks a version's files as no longer kept.
func (s *Server) Purge(slug, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drops[slug].version(id).Purged = true
}

// Drop answers a fake drop by slug.
func (s *Server) Drop(slug string) *Drop {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.drops[slug]
}

func (s *Server) addVersionLocked(d *Drop, base string, by Member, note string, files map[string][]byte) *Version {
	s.seq++
	v := &Version{ID: fmt.Sprintf("D%02d", s.seq), Number: len(d.Versions) + 1, Status: "ready", Base: base, By: by, Note: note, Files: files,
		At: Now.Add(time.Duration(s.seq) * time.Minute)}
	d.Versions = append(d.Versions, v)
	return v
}

func (s *Server) goLiveLocked(d *Drop, v *Version) {
	if cur := d.version(d.Live); cur != nil && cur != v {
		cur.Status = "superseded"
	}
	v.Status, v.HeldBy, d.Live = "live", "", v.ID
}

func (d *Drop) version(id string) *Version {
	for _, v := range d.Versions {
		if v.ID == id {
			return v
		}
	}
	return nil
}

// root is the published version under v: v itself when it is or was live.
func (d *Drop) root(v *Version) *Version {
	for depth := 0; v != nil && depth < 1000; depth++ {
		if v.Status == "live" || v.Status == "superseded" {
			return v
		}
		v = d.version(v.Base)
	}
	return nil
}

func sameFiles(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for p, x := range a {
		if y, ok := b[p]; !ok || sum(x) != sum(y) {
			return false
		}
	}
	return true
}

// publishable is the publish rule of design 2026-11-11 section 6.6.
func (d *Drop) publishable(v *Version) bool {
	switch v.Status {
	case "superseded":
		return true
	case "ready":
	default:
		return false
	}
	live := d.version(d.Live)
	if live == nil {
		return true
	}
	// As the server decides it: the root is live, or holds exactly the live version's files.
	r := d.root(v)
	return r != nil && (r.ID == live.ID || (!r.Purged && sameFiles(r.Files, live.Files)))
}

// refusal is the 409 body for publishing v.
func (d *Drop) refusal(v *Version) map[string]any {
	live := d.version(d.Live)
	r := d.root(v)
	var root map[string][]byte
	if r != nil {
		root = r.Files
	}
	var changed []map[string]any
	for p, b := range live.Files {
		o, ok := root[p]
		switch {
		case !ok:
			changed = append(changed, map[string]any{"path": p, "change": "added"})
		case sum(o) != sum(b):
			changed = append(changed, map[string]any{"path": p, "change": "modified"})
		}
	}
	for p := range root {
		if _, ok := live.Files[p]; !ok {
			changed = append(changed, map[string]any{"path": p, "change": "removed"})
		}
	}
	sort.Slice(changed, func(i, j int) bool { return changed[i]["path"].(string) < changed[j]["path"].(string) })
	yours := []string{}
	for p, b := range v.Files {
		if o, ok := root[p]; !ok || sum(o) != sum(b) {
			yours = append(yours, p)
		}
	}
	for p := range root {
		if _, ok := v.Files[p]; !ok {
			yours = append(yours, p)
		}
	}
	sort.Strings(yours)
	// As the server answers it: the publisher's member id.
	out := map[string]any{"live": map[string]any{"deploy": live.ID, "version": live.Number, "by": live.By.ID, "at": live.At, "note": live.Note},
		"changed": changed, "yours": yours}
	if r != nil {
		out["root"] = r.ID
	}
	return out
}

func (s *Server) versionRepr(d *Drop, v *Version) map[string]any {
	out := map[string]any{"id": v.ID, "version": v.Number, "status": v.Status, "note": v.Note, "live": v.ID == d.Live,
		"publishable": d.publishable(v), "createdAt": v.At, "finishedAt": v.At,
		"createdBy": map[string]any{"id": v.By.ID, "email": v.By.Email, "name": v.By.Name}, "fileCount": len(v.Files), "purged": v.Purged}
	if v.Base != "" {
		out["base"] = v.Base
	}
	if r := d.root(v); r != nil {
		out["root"] = r.ID
	}
	if v.HeldBy != "" && !d.publishable(v) {
		out["held"] = d.refusal(v)
	}
	return out
}

func (s *Server) dropRepr(d *Drop) map[string]any {
	vis := d.Visibility
	if vis == "" {
		vis = "public"
	}
	u := "https://" + d.Slug + ".drop.example.com"
	if s.LocalHosts {
		u = s.Host.URL
	}
	out := map[string]any{"slug": d.Slug, "type": d.Type, "url": u, "visibility": vis, "retention": "30d",
		"owner": map[string]any{"id": d.Owner.ID, "email": d.Owner.Email, "name": d.Owner.Name}, "name": d.Name, "description": d.Description}
	if live := d.version(d.Live); live != nil {
		out["currentDeploy"] = map[string]any{"id": live.ID, "version": live.Number}
	}
	return out
}

func (d *Drop) canEdit(m Member) bool { return m.ID == d.Owner.ID || d.Editors[m.ID] }

func init() {
	setupDrops = func(s *Server) {
		s.routeDrops()
		s.routeDropList()
		s.routeDB()
		s.routeAssets()
		s.routePlans()
	}
}

// routeDrops mounts the drop routes the CLI reads.
func (s *Server) routeDropList() {
	s.Mux.HandleFunc("GET /api/v1/drops", func(w http.ResponseWriter, r *http.Request) {
		m, ok := s.Member(r)
		if !ok {
			Problem(w, http.StatusUnauthorized, "Unauthorized", "", nil)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		slugs := make([]string, 0, len(s.drops))
		for slug, d := range s.drops {
			if r.URL.Query().Get("all") == "true" || d.Owner.ID == m.ID {
				slugs = append(slugs, slug)
			}
		}
		sort.Strings(slugs)
		items := []any{}
		for _, slug := range slugs {
			items = append(items, s.dropRepr(s.drops[slug]))
		}
		JSON(w, http.StatusOK, map[string]any{"items": items})
	})
	s.Mux.HandleFunc("PATCH /api/v1/drops/{slug}", func(w http.ResponseWriter, r *http.Request) {
		d, _, ok := s.dropFor(w, r, true)
		if !ok {
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		defer s.mu.Unlock()
		if n := body["slug"]; n != "" && n != d.Slug {
			if _, taken := s.drops[n]; taken {
				Problem(w, http.StatusConflict, "Slug taken", "", nil)
				return
			}
			delete(s.drops, d.Slug)
			d.Slug = n
			s.drops[n] = d
		}
		if v, ok := body["name"]; ok {
			d.Name = v
		}
		if v, ok := body["description"]; ok {
			d.Description = v
		}
		if v, ok := body["visibility"]; ok {
			d.Visibility = v
		}
		JSON(w, http.StatusOK, s.dropRepr(d))
	})
	s.Mux.HandleFunc("DELETE /api/v1/drops/{slug}", func(w http.ResponseWriter, r *http.Request) {
		d, _, ok := s.dropFor(w, r, true)
		if !ok {
			return
		}
		s.mu.Lock()
		delete(s.drops, d.Slug)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	s.Mux.HandleFunc("GET /api/v1/slugs/{slug}", func(w http.ResponseWriter, r *http.Request) {
		JSON(w, http.StatusOK, map[string]any{"available": false, "suggestions": []string{r.PathValue("slug") + "-2", r.PathValue("slug") + "-3"}})
	})
	s.Mux.HandleFunc("GET /api/v1/types", func(w http.ResponseWriter, r *http.Request) {
		JSON(w, http.StatusOK, map[string]any{"items": []any{map[string]any{"type": "site", "title": "Site", "summary": "A static website: an index.html and the files it uses.", "guide": "/api/v1/types/site/guide"}}})
	})
	s.Mux.HandleFunc("GET /api/v1/types/{type}/guide", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("type") != "site" {
			Problem(w, http.StatusNotFound, "Not found", "There is no guide for that type.", nil)
			return
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = w.Write([]byte("# Sites\n\nA site is a static website.\n"))
	})
}

func (s *Server) routeDrops() {
	s.Members["pat-bob"] = Bob
	s.drops = map[string]*Drop{}
	s.Mux.HandleFunc("GET /api/v1/drops/{slug}", func(w http.ResponseWriter, r *http.Request) {
		d, _, ok := s.dropFor(w, r, false)
		if ok {
			JSON(w, http.StatusOK, s.dropRepr(d))
		}
	})
	s.Mux.HandleFunc("GET /api/v1/drops/{slug}/deploys", func(w http.ResponseWriter, r *http.Request) {
		d, _, ok := s.dropFor(w, r, false)
		if !ok {
			return
		}
		items := []any{}
		for i := len(d.Versions) - 1; i >= 0; i-- {
			if d.Versions[i].Status != "planned" {
				items = append(items, s.versionRepr(d, d.Versions[i]))
			}
		}
		JSON(w, http.StatusOK, map[string]any{"items": items})
	})
	s.Mux.HandleFunc("GET /api/v1/drops/{slug}/deploys/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		_, v, ok := s.versionFor(w, r)
		if !ok {
			return
		}
		items := []any{}
		paths := make([]string, 0, len(v.Files))
		for p := range v.Files {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			items = append(items, map[string]any{"path": p, "size": len(v.Files[p]), "sha256": sum(v.Files[p]), "contentType": "application/octet-stream"})
		}
		JSON(w, http.StatusOK, map[string]any{"items": items})
	})
	s.Mux.HandleFunc("GET /api/v1/drops/{slug}/deploys/{id}/files/{path...}", func(w http.ResponseWriter, r *http.Request) {
		_, v, ok := s.versionFor(w, r)
		if !ok {
			return
		}
		if s.FailFiles {
			Problem(w, http.StatusInternalServerError, "Internal error", "", nil)
			return
		}
		b, ok := v.Files[r.PathValue("path")]
		if !ok {
			Problem(w, http.StatusNotFound, "Not found", "That version has no such file.", nil)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(b)
	})
	s.Mux.HandleFunc("GET /api/v1/drops/{slug}/deploys/{id}/archive", func(w http.ResponseWriter, r *http.Request) {
		if s.FailFiles {
			Problem(w, http.StatusInternalServerError, "Internal error", "", nil)
			return
		}
		_, v, ok := s.versionFor(w, r)
		if !ok {
			return
		}
		s.mu.Lock()
		s.Archives++
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/zip")
		zw := zip.NewWriter(w)
		paths := make([]string, 0, len(v.Files))
		for p := range v.Files {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			f, _ := zw.Create(p)
			_, _ = f.Write(v.Files[p])
		}
		_ = zw.Close()
	})
}

// dropFor resolves the drop in the path for the caller; edit says the caller must edit it.
func (s *Server) dropFor(w http.ResponseWriter, r *http.Request, edit bool) (*Drop, Member, bool) {
	m, ok := s.Member(r)
	if !ok {
		Problem(w, http.StatusUnauthorized, "Unauthorized", "Log in or present a bearer token.", nil)
		return nil, m, false
	}
	s.mu.Lock()
	d := s.drops[r.PathValue("slug")]
	s.mu.Unlock()
	if d == nil {
		Problem(w, http.StatusNotFound, "Not found", "No such drop.", nil)
		return nil, m, false
	}
	if edit && !d.canEdit(m) {
		Problem(w, http.StatusForbidden, "Forbidden", "Only the owner, an editor or an admin can do this.", nil)
		return nil, m, false
	}
	return d, m, true
}

func (s *Server) versionFor(w http.ResponseWriter, r *http.Request) (*Drop, *Version, bool) {
	d, _, ok := s.dropFor(w, r, true)
	if !ok {
		return nil, nil, false
	}
	s.mu.Lock()
	v := d.version(r.PathValue("id"))
	s.mu.Unlock()
	if v == nil {
		Problem(w, http.StatusNotFound, "Not found", "No such version.", nil)
		return nil, nil, false
	}
	if v.Purged {
		Problem(w, http.StatusGone, "Version gone", "That version's files are no longer kept.", nil)
		return nil, nil, false
	}
	return d, v, true
}
