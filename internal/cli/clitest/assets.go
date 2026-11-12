package clitest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"time"
)

// Asset is one uploaded asset on the fake.
type Asset struct {
	ID, Name, Type, By string
	Bytes              []byte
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
				if a.ID == id {
					w.Header().Set("Content-Type", a.Type)
					_, _ = w.Write(a.Bytes)
					return
				}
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
			items = append(items, map[string]any{"id": a.ID, "url": "/_dropshelf/assets/" + a.ID, "name": a.Name, "type": a.Type,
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
		s.assets[d.Slug] = keep
		w.WriteHeader(http.StatusNoContent)
	})
}
