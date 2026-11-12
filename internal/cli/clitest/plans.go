package clitest

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
)

// plan is an open plan on the fake: the version to be, and what it still needs.
type plan struct {
	drop    *Drop
	version *Version
	need    map[string]string // path -> sha256
	got     map[string][]byte
	publish bool
	isNew   bool
}

// Plans is every plan body the fake received, decoded.
func (s *Server) Plans() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]any(nil), s.planBodies...)
}

// HoldWait, when set, makes GET /api/v1/deploys/{id} wait on it before answering.
// MismatchOnce makes the next file send answer 422. QuotaFull makes every plan a 403.

func (s *Server) routePlans() {
	s.plans = map[string]*plan{}
	s.Mux.HandleFunc("POST /api/v1/drops", func(w http.ResponseWriter, r *http.Request) { s.planDrop(w, r, nil) })
	s.Mux.HandleFunc("POST /api/v1/drops/{slug}/deploys", func(w http.ResponseWriter, r *http.Request) {
		d, _, ok := s.dropFor(w, r, true)
		if ok {
			s.planDrop(w, r, d)
		}
	})
	s.Mux.HandleFunc("PUT /api/v1/deploys/{id}/files/{path...}", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		p := s.plans[r.PathValue("id")]
		path := r.PathValue("path")
		if p == nil {
			Problem(w, http.StatusConflict, "Not an open plan", "", nil)
			return
		}
		want, ok := p.need[path]
		if !ok {
			Problem(w, http.StatusBadRequest, "Not needed", "", nil)
			return
		}
		if s.MismatchOnce || sum(b) != want {
			s.MismatchOnce = false
			Problem(w, http.StatusUnprocessableEntity, "Hash mismatch", fmt.Sprintf("%q does not match", path), nil)
			return
		}
		s.Sends++
		p.got[path] = b
		w.WriteHeader(http.StatusNoContent)
	})
	s.Mux.HandleFunc("POST /api/v1/deploys/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if s.MaxZipBytes > 0 && len(b) > s.MaxZipBytes {
			Problem(w, http.StatusRequestEntityTooLarge, "Too large", "the zip is over the instance's cap", nil)
			return
		}
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			Problem(w, http.StatusUnprocessableEntity, "Zip rejected", "", nil)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		p := s.plans[r.PathValue("id")]
		if p == nil {
			Problem(w, http.StatusConflict, "Not an open plan", "", nil)
			return
		}
		s.Zips++
		for _, f := range zr.File {
			rc, _ := f.Open()
			body, _ := io.ReadAll(rc)
			_ = rc.Close()
			if sum(body) != p.need[f.Name] {
				Problem(w, http.StatusUnprocessableEntity, "Hash mismatch", f.Name, nil)
				return
			}
			p.got[f.Name] = body
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.Mux.HandleFunc("POST /api/v1/deploys/{id}/commit", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.BusyCommits > 0 {
			s.BusyCommits--
			w.Header().Set("Retry-After", "5")
			Problem(w, http.StatusServiceUnavailable, "Too many deploys in flight", "Retry shortly.", nil)
			return
		}
		p := s.plans[r.PathValue("id")]
		if p == nil {
			Problem(w, http.StatusConflict, "Not an open plan", "", nil)
			return
		}
		var missing []string
		for path := range p.need {
			if _, ok := p.got[path]; !ok {
				missing = append(missing, path)
			}
		}
		if len(missing) > 0 {
			sort.Strings(missing)
			Problem(w, http.StatusConflict, "Files needed", "Send these files and commit again.", map[string]any{"need": missing})
			return
		}
		for path, b := range p.got {
			p.version.Files[path] = b
		}
		d, v := p.drop, p.version
		delete(s.plans, v.ID)
		v.Number = 0
		for _, x := range d.Versions {
			if x.Number > v.Number {
				v.Number = x.Number
			}
		}
		v.Number++
		v.Status = "ready"
		if p.publish {
			if d.publishable(v) {
				s.goLiveLocked(d, v)
			} else {
				v.HeldBy = d.Live
			}
		}
		if s.LoseCommitAnswer {
			s.LoseCommitAnswer = false
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		JSON(w, http.StatusAccepted, map[string]any{"deploy": map[string]any{"id": v.ID, "version": v.Number, "status": "pending"}, "drop": s.dropRepr(d), "queries": []any{}})
	})
	s.Mux.HandleFunc("DELETE /api/v1/deploys/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		p := s.plans[r.PathValue("id")]
		if p == nil {
			Problem(w, http.StatusConflict, "Not an open plan", "", nil)
			return
		}
		delete(s.plans, r.PathValue("id"))
		p.version.Status = "failed"
		s.Abandoned++
		w.WriteHeader(http.StatusNoContent)
	})
	s.Mux.HandleFunc("GET /api/v1/deploys/{id}", func(w http.ResponseWriter, r *http.Request) {
		if h := s.HoldWait; h != nil {
			<-h
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, d := range s.drops {
			if v := d.version(r.PathValue("id")); v != nil {
				out := s.versionRepr(d, v)
				if v.ID == d.Live {
					out["drop"] = s.dropRepr(d)
				}
				JSON(w, http.StatusOK, out)
				return
			}
		}
		Problem(w, http.StatusNotFound, "Not found", "", nil)
	})
	s.Mux.HandleFunc("POST /api/v1/drops/{slug}/deploys/{id}/publish", func(w http.ResponseWriter, r *http.Request) {
		d, _, ok := s.dropFor(w, r, true)
		if !ok {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		v := d.version(r.PathValue("id"))
		if v == nil {
			Problem(w, http.StatusNotFound, "Not found", "", nil)
			return
		}
		if v.ID == d.Live {
			Problem(w, http.StatusConflict, "Already live", "That version is already live.", nil)
			return
		}
		if r.URL.Query().Get("force") != "true" && !d.publishable(v) {
			Problem(w, http.StatusConflict, "Live version moved on", fmt.Sprintf("v%d was published after this version was started; bring its changes in first", d.version(d.Live).Number), d.refusal(v))
			return
		}
		s.goLiveLocked(d, v)
		JSON(w, http.StatusOK, s.dropRepr(d))
	})
}

func (s *Server) planDrop(w http.ResponseWriter, r *http.Request, d *Drop) {
	m, ok := s.Member(r)
	if !ok {
		Problem(w, http.StatusUnauthorized, "Unauthorized", "", nil)
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		Problem(w, http.StatusBadRequest, "Invalid plan", err.Error(), nil)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.planBodies = append(s.planBodies, body)
	if s.QuotaFull {
		Problem(w, http.StatusForbidden, "Storage quota reached", "Delete a drop or shrink this one before uploading more.", nil)
		return
	}
	isNew := d == nil
	files := map[string][]byte{}
	baseID, _ := body["base"].(string)
	if isNew {
		slug, _ := body["slug"].(string)
		if slug == "" {
			slug = fmt.Sprintf("gen-%d", len(s.drops)+1)
		}
		if _, taken := s.drops[slug]; taken {
			Problem(w, http.StatusConflict, "Slug taken", "", map[string]any{"suggestions": []string{slug + "-2"}})
			return
		}
		typ, _ := body["type"].(string)
		d = &Drop{Slug: slug, Type: typ, Owner: m, Editors: map[string]bool{}}
	} else {
		if d.Live != "" && baseID == "" {
			Problem(w, http.StatusBadRequest, "Missing base", "", nil)
			return
		}
		if baseID != "" {
			b := d.version(baseID)
			if b == nil || b.Status == "purged" {
				Problem(w, http.StatusConflict, "Base gone", "", map[string]any{"baseGone": true})
				return
			}
			for p, x := range b.Files {
				files[p] = x
			}
		}
	}
	held := map[string]bool{}
	for _, v := range d.Versions {
		for _, x := range v.Files {
			held[sum(x)] = true
		}
	}
	need := map[string]string{}
	changes, _ := body["changes"].(map[string]any)
	for p, c := range changes {
		if c == nil {
			delete(files, p)
			continue
		}
		f := c.(map[string]any)
		if content, ok := f["content"].(string); ok {
			b := []byte(content)
			if f["encoding"] == "base64" {
				b, _ = base64.StdEncoding.DecodeString(content)
			}
			files[p] = b
			continue
		}
		sha, _ := f["sha256"].(string)
		var found []byte
		for _, v := range d.Versions {
			for _, x := range v.Files {
				if sum(x) == sha {
					found = x
				}
			}
		}
		if found != nil {
			files[p] = found
		} else {
			need[p] = sha
		}
	}
	if !isNew && baseID != "" && len(need) == 0 && sameFiles(files, d.version(baseID).Files) {
		JSON(w, http.StatusOK, map[string]any{"unchanged": true})
		return
	}
	if isNew {
		s.drops[d.Slug] = d
	}
	note, _ := body["note"].(string)
	v := s.addVersionLocked(d, baseID, m, note, files)
	v.Status, v.Number = "planned", 0
	publish := isNew
	if p, ok := body["publish"].(bool); ok {
		publish = p
	}
	s.plans[v.ID] = &plan{drop: d, version: v, need: need, got: map[string][]byte{}, publish: publish, isNew: isNew}
	needList := []string{}
	for p := range need {
		needList = append(needList, p)
	}
	sort.Strings(needList)
	needList = append(needList, s.ExtraNeed...)
	JSON(w, http.StatusCreated, map[string]any{"deploy": v.ID, "slug": d.Slug, "need": needList, "expiresAt": Now.Add(600e9)})
}
