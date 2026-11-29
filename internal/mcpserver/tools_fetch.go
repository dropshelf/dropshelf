package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dropshelf/dropshelf/internal/api"
	"github.com/dropshelf/dropshelf/internal/obs"
)

// fetch_from_drop is dropshelf fetch for an agent that has no shell: one request to the drop's own
// address, signed in as the token's owner. It is the only tool that does not go through the API:
// the drop hosts are a separate handler, which takes the same bearer token a script would send, so
// the request is checked there exactly as one from the network. It runs no JavaScript.

const (
	// maxFetchBody is how much of an answer's body the tool hands back. A page or a list of documents
	// fits; the rest of a larger answer is cut, and the result says so.
	maxFetchBody = 64 << 10
	// fetchTimeout bounds a request the drop host does not finish on its own.
	fetchTimeout = 20 * time.Second
)

type fetchIn struct {
	Slug        string `json:"slug" jsonschema:"the drop's name, the first label of its address"`
	Path        string `json:"path,omitempty" jsonschema:"a path on the drop's own address, with its query: / for the page, /_dropshelf/me for the visitor, /_dropshelf/db/<collection> for documents; / when omitted"`
	Method      string `json:"method,omitempty" jsonschema:"the HTTP method; GET when omitted, POST when there is a body"`
	Body        string `json:"body,omitempty" jsonschema:"the request body as text, JSON for the /_dropshelf/ routes"`
	ContentType string `json:"content_type,omitempty" jsonschema:"the body's content type; application/json when omitted"`
	Version     int    `json:"version,omitempty" jsonschema:"request this version's preview instead of the live drop, to check a draft before publish_version; a preview reads and writes the drop's real documents"`
}

// cappedRecorder is the response writer fetch_from_drop hands the drop host: it keeps the head of
// the body and counts the rest, so a 25 MB file asked for costs the tool 64 KB and not the file.
type cappedRecorder struct {
	header http.Header
	status int
	wrote  bool
	kept   []byte
	total  int
}

func (c *cappedRecorder) Header() http.Header { return c.header }

func (c *cappedRecorder) WriteHeader(status int) {
	if !c.wrote {
		c.status, c.wrote = status, true
	}
}

func (c *cappedRecorder) Write(b []byte) (int, error) {
	c.wrote = true
	if room := maxFetchBody + utf8.UTFMax - len(c.kept); room > 0 {
		c.kept = append(c.kept, b[:min(room, len(b))]...)
	}
	c.total += len(b)
	return len(b), nil
}

func (s *server) fetchTools() []toolSpec {
	if s.cfg.Drops == nil {
		return nil
	}
	return []toolSpec{{"fetch_from_drop", s.fetchFromDropTool}}
}

func (s *server) fetchFromDropTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "fetch_from_drop", Description: "Send one request to a drop's own address, signed in as the token's owner, and read the answer: the page as it is served, or a route the page's script calls, such as /_dropshelf/me or /_dropshelf/db/<collection>; get_platform_guide with section routes lists them with their methods. Use it to check a drop, or with version a draft's preview before publishing, without a browser. With a browser of your own, get_browser_link signs it in instead. It runs no JavaScript, so it shows what the page is sent, not what it draws. A write (POST, PUT, DELETE) changes the drop's real documents, as the page would, on a preview too. The answer is the status, the content type and the body as text, cut at 64 KB; a redirect is not followed and a live stream (_events) is not read.",
		Annotations: anyRequest}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in fetchIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		refuse := func(format string, args ...any) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(format, args...)}}}, nil, nil
		}
		reqPath := in.Path
		if reqPath == "" {
			reqPath = "/"
		}
		ref, err := url.Parse(reqPath)
		if err != nil || !api.ValidDropPath(reqPath) {
			return refuse("%q is not a path on the drop's own address: give one that starts with /, such as /_dropshelf/me", in.Path)
		}
		if strings.HasSuffix(ref.Path, "/_events") {
			return refuse("%s is a live stream, which this tool does not read: GET the collection itself for its documents", ref.Path)
		}
		method := strings.ToUpper(strings.TrimSpace(in.Method))
		if method == "" {
			method = http.MethodGet
			if in.Body != "" {
				method = http.MethodPost
			}
		}
		hdr := outer(req.Extra)
		drop, fail, err := s.readJSON(ctx, hdr, tok, dropPath(in.Slug), in.Slug)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		address, _ := drop["url"].(string)
		if in.Version != 0 {
			page, fail, err := s.readJSON(ctx, hdr, tok, dropPath(in.Slug)+"/deploys", in.Slug)
			if err != nil || fail != nil {
				return fail, nil, err
			}
			found := false
			items, _ := page["items"].([]any)
			for _, it := range items {
				v, _ := it.(map[string]any)
				if n, _ := v["version"].(float64); int(n) != in.Version {
					continue
				}
				found = true
				// The live version is the drop's own address.
				if live, _ := v["live"].(bool); !live {
					preview, _ := v["previewUrl"].(string)
					if preview == "" {
						return refuse("version %d of %s has no preview address: list_versions shows the versions that are kept", in.Version, in.Slug)
					}
					address = preview
				}
				break
			}
			if !found {
				return refuse("%s has no version %d: list_versions shows its versions", in.Slug, in.Version)
			}
		} else if drop["currentDeploy"] == nil {
			return refuse("%s has no live version yet: pass version to read a draft's preview, and list_versions shows them", in.Slug)
		}
		base, err := url.Parse(address)
		if err != nil || base.Host == "" {
			return nil, nil, fmt.Errorf("mcp: the drop's address %q is not a URL", address)
		}
		target := base.ResolveReference(ref)

		ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
		defer cancel()
		var body io.Reader
		if in.Body != "" {
			body = strings.NewReader(in.Body)
		}
		r, err := http.NewRequestWithContext(ctx, method, target.String(), body)
		if err != nil {
			return refuse("%q is not an HTTP method", in.Method)
		}
		r.Host = base.Host
		if r.Body == nil {
			r.Body = http.NoBody // as a request from the network has, so a handler may read it
		}
		r.Header.Set("Authorization", tok)
		if ua := hdr.Get("User-Agent"); ua != "" {
			r.Header.Set("User-Agent", ua)
		}
		// The platform's write routes take JSON and refuse a write that does not say so, body or none.
		if in.Body != "" || (in.ContentType == "" && (method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch)) || in.ContentType != "" {
			ct := in.ContentType
			if ct == "" {
				ct = "application/json"
			}
			r.Header.Set("Content-Type", ct)
		}
		// The drop host's log lines carry the id of the agent's request, as the API's do.
		rid := obs.RequestIDFrom(ctx)
		if rid == "" {
			rid = hdr.Get("X-Request-Id")
		}
		if rid != "" {
			r.Header.Set("X-Request-Id", rid)
		}
		rec := &cappedRecorder{header: http.Header{}, status: http.StatusOK}
		if err := s.drops.serve(rec, r); err != nil {
			return nil, nil, err
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return refuse("%s %s on %s did not finish in %s", method, reqPath, in.Slug, fetchTimeout)
		}
		out := map[string]any{"status": rec.status, "contentType": rec.header.Get("Content-Type"), "url": target.String()}
		if loc := rec.header.Get("Location"); loc != "" {
			out["location"] = loc
		}
		summary := fmt.Sprintf("%s %s on %s answered %d %s", method, reqPath, in.Slug, rec.status, http.StatusText(rec.status))
		// What is kept is judged, not the whole answer: a cut may fall inside a character, so the kept
		// bytes are trimmed back to the last whole one before they are read as text.
		kept := rec.kept
		if rec.total > maxFetchBody {
			kept = kept[:maxFetchBody]
			for n := 0; n < utf8.UTFMax-1 && len(kept) > 0 && !utf8.Valid(kept); n++ {
				kept = kept[:len(kept)-1]
			}
		}
		switch {
		case !utf8.Valid(kept):
			// JSON would mangle bytes that are not text.
			out["bodyOmitted"] = fmt.Sprintf("the body is %d bytes that are not text", rec.total)
		case rec.total > maxFetchBody:
			out["body"], out["truncated"] = string(kept), true
			summary += fmt.Sprintf("; the first %d of %d bytes are shown", len(kept), rec.total)
		default:
			out["body"] = string(kept)
		}
		if rec.status == http.StatusUnauthorized {
			summary += "; the drop's address did not accept this sign-in"
		}
		// The status is the answer whatever it is: an agent checking that a visitor is refused wants
		// the 403 as a result, not as a failed tool.
		return ok(summary, out), out, nil
	})
}
