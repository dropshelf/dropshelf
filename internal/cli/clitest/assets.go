package clitest

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"
)

// Asset is one uploaded asset on the fake. URL replaces the listed address; Redirect makes the drop
// host answer with a redirect there; Truncate makes it promise more bytes than it sends.
type Asset struct {
	ID, Name, Type, By string
	Bytes              []byte
	URL, Redirect      string
	Truncate           bool
}

// AddAsset stores an uploaded asset on slug.
func (s *Server) AddAsset(slug string, a Asset) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.assets == nil {
		s.assets = map[string][]Asset{}
	}
	s.assets[slug] = append(s.assets[slug], a)
}

// HostAgents is every User-Agent header the drop host saw.
func (s *Server) HostAgents() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.hostAgents...)
}

// HostAuth is every Authorization header the drop host saw.
func (s *Server) HostAuth() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.hostAuth...)
}

func (s *Server) routeAssets() {
	// The drop host: one server answering /_dropshelf/assets/{id} for every drop, as a drop's own
	// address would, with the bearer token.
	s.Host = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hostAuth = append(s.hostAuth, r.Header.Get("Authorization"))
		s.hostAgents = append(s.hostAgents, r.Header.Get("User-Agent"))
		s.mu.Unlock()
		if _, ok := s.Member(r); !ok {
			http.Error(w, "sign in", http.StatusUnauthorized)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/_dropshelf/assets/")
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, list := range s.assets {
			for _, a := range list {
				if a.ID != id {
					continue
				}
				if a.Redirect != "" {
					http.Redirect(w, r, a.Redirect, http.StatusFound)
					return
				}
				w.Header().Set("Content-Type", a.Type)
				if a.Truncate {
					w.Header().Set("Content-Length", strconv.Itoa(len(a.Bytes)+100))
				}
				_, _ = w.Write(a.Bytes)
				return
			}
		}
		http.NotFound(w, r)
	}))
	s.Mux.HandleFunc("GET /api/v1/drops/{slug}/assets", func(w http.ResponseWriter, r *http.Request) {
		if s.AssetsOff {
			Problem(w, http.StatusNotFound, "Not found", "this instance does not enable uploaded assets", nil)
			return
		}
		d, _, ok := s.dropFor(w, r, true)
		if !ok {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		items := []any{}
		var used int64
		for _, a := range s.assets[d.Slug] {
			u := "/_dropshelf/assets/" + a.ID
			if a.URL != "" {
				u = a.URL
			}
			items = append(items, map[string]any{"id": a.ID, "url": u, "name": a.Name, "type": a.Type,
				"size": len(a.Bytes), "createdBy": a.By, "createdAt": Now.Add(-time.Hour)})
			used += int64(len(a.Bytes))
		}
		JSON(w, http.StatusOK, map[string]any{"items": items, "next": nil, "usage": map[string]any{"usedBytes": used, "maxBytes": 1 << 20, "maxFileBytes": 1 << 18}})
	})
	s.Mux.HandleFunc("DELETE /api/v1/drops/{slug}/assets/{id}", func(w http.ResponseWriter, r *http.Request) {
		d, _, ok := s.dropFor(w, r, true)
		if !ok {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		var keep []Asset
		for _, a := range s.assets[d.Slug] {
			if a.ID != r.PathValue("id") {
				keep = append(keep, a)
			}
		}
		if len(keep) == len(s.assets[d.Slug]) {
			Problem(w, http.StatusNotFound, "Not found", "No such asset.", nil)
			return
		}
		s.assets[d.Slug] = keep
		w.WriteHeader(http.StatusNoContent)
	})
}
