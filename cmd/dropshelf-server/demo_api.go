package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// demo api-server is a small JSON API for the development stack: the service status of Bayview,
// the demos' fictional streaming company, behind one bearer token. An admin adds it as a source
// that calls an API, or dropshelf-server demo install registers it as the source demo-api for the
// demo-status drop. Its answers are fixed and easy to recognise, it keeps nothing, and it is not
// for production.

const usageDemoAPI = `usage: dropshelf-server demo api-server [--addr :8091] [--token demo-api]
       serves a demo JSON API: GET /v1/services, GET /v1/services/<id>/incidents,
       GET /v1/services/<id>/oncall and POST /v1/search, each with the bearer token
       the data is fictional and the default token is public: for a development stack only.
       --addr :8091 listens on every interface; give a host to listen on one`

// demoAPIToken is the token the demo API takes unless it is started with another.
const demoAPIToken = "demo-api"

type demoService struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	State     string  `json:"state"`
	Uptime    float64 `json:"uptime"`
	LatencyMS int     `json:"latency_ms"`
	Region    string  `json:"region"`
	Owner     string  `json:"owner"`
}

type demoIncident struct {
	ID        string `json:"id"`
	Service   string `json:"service"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	StartedAt string `json:"started_at"`
	Minutes   int    `json:"minutes"`
	Summary   string `json:"summary"`
}

var demoServices = []demoService{
	{"pairing", "TV pairing", "degraded", 99.12, 840, "us-west", "Devices"},
	{"playback", "Playback", "operational", 99.98, 120, "us-west", "Streaming"},
	{"search", "Search", "operational", 99.95, 95, "us-east", "Discovery"},
	{"sign-in", "Sign-in", "operational", 99.99, 60, "us-east", "Accounts"},
	{"payments", "Payments", "operational", 99.97, 210, "us-east", "Billing"},
	{"catalogue", "Catalogue", "down", 97.4, 0, "eu-north", "Discovery"},
}

var demoIncidents = []demoIncident{
	{"INC-214", "pairing", "Pairing codes expire after one minute", "monitoring", "2026-12-04T17:12:00Z", 52, "A cache setting cut the life of a pairing code from ten minutes to one. New TVs could not finish setup."},
	{"INC-201", "pairing", "Pairing page slow for new TVs", "resolved", "2026-11-26T08:40:00Z", 31, "A cold start in us-west made the first pairing request take over five seconds."},
	{"INC-188", "pairing", "QR code missing on the pairing screen", "resolved", "2026-11-12T19:05:00Z", 14, "An image host answered 404 for fourteen minutes after a deploy."},
	{"INC-213", "catalogue", "Catalogue returns no titles in eu-north", "investigating", "2026-12-06T06:30:00Z", 45, "The index rebuild stopped halfway, so the region serves an empty list."},
	{"INC-207", "playback", "Buffering during the evening peak", "resolved", "2026-11-30T03:15:00Z", 22, "One edge location ran out of capacity for twenty-two minutes."},
	{"INC-196", "payments", "Card renewals delayed", "resolved", "2026-11-20T10:00:00Z", 58, "The payment provider queued renewals for an hour."},
	{"INC-190", "search", "Search suggestions out of date", "resolved", "2026-11-15T14:20:00Z", 120, "Suggestions lagged two hours behind the catalogue."},
}

// demoAPIHandler is the demo API, which answers the bearer token and nobody else.
func demoAPIHandler(token string) http.Handler {
	answer := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	fail := func(w http.ResponseWriter, status int, code, message string) {
		answer(w, status, map[string]string{"error": code, "message": message})
	}
	service := func(id string) bool {
		for _, s := range demoServices {
			if s.ID == id {
				return true
			}
		}
		return false
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/services", func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusOK, demoServices) })
	mux.HandleFunc("GET /v1/services/{id}/incidents", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !service(id) {
			fail(w, http.StatusNotFound, "not_found", "No such service.")
			return
		}
		status := r.URL.Query().Get("status")
		out := []demoIncident{}
		for _, in := range demoIncidents {
			if in.Service == id && (status == "" || in.Status == status) {
				out = append(out, in)
			}
		}
		answer(w, http.StatusOK, out)
	})
	// Who is on call, with a phone number: data a status page should not show, so a grant that
	// leaves this path out has something to keep back.
	mux.HandleFunc("GET /v1/services/{id}/oncall", func(w http.ResponseWriter, r *http.Request) {
		if !service(r.PathValue("id")) {
			fail(w, http.StatusNotFound, "not_found", "No such service.")
			return
		}
		answer(w, http.StatusOK, map[string]string{"service": r.PathValue("id"), "name": "Sam Rivera", "phone": "+1 415 555 0134"})
	})
	mux.HandleFunc("POST /v1/search", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Q string `json:"q"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
			fail(w, http.StatusBadRequest, "bad_request", `Send {"q": "words"}.`)
			return
		}
		q := strings.ToLower(strings.TrimSpace(in.Q))
		items := []demoIncident{}
		for _, inc := range demoIncidents {
			if q == "" || strings.Contains(strings.ToLower(inc.Title+" "+inc.Summary+" "+inc.Service), q) {
				items = append(items, inc)
			}
		}
		answer(w, http.StatusOK, map[string]any{"total": len(items), "items": items})
	})
	// A path that is there, asked with another method.
	for _, path := range []string{"/v1/services", "/v1/services/{id}/incidents", "/v1/services/{id}/oncall", "/v1/search"} {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			fail(w, http.StatusMethodNotAllowed, "method_not_allowed", "This path does not take that method.")
		})
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, "not_found", "No such path.")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			fail(w, http.StatusUnauthorized, "unauthorized", "Send the API token as a bearer token.")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func demoAPICommand(args []string, _, stderr io.Writer) int {
	fs := flag.NewFlagSet("demo api-server", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", ":8091", "address to listen on")
	token := fs.String("token", demoAPIToken, "the bearer token the API takes")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, usageDemoAPI)
		return 2
	}
	srv := &http.Server{Addr: *addr, Handler: demoAPIHandler(*token), ReadHeaderTimeout: 10 * time.Second}
	_, _ = fmt.Fprintf(stderr, "demo API on %s, under /v1\n", *addr)
	if err := srv.ListenAndServe(); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
