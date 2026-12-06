package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

// client talks to the load stack the way test/load/lib.js does: every request is dialled at the
// control plane's port on loopback, and a request meant for a drop carries the drop's own name in
// the Host header. A drop's name is <slug>.<base domain>, under .localhost, which browsers resolve
// to loopback and system resolvers do not, so the address is fixed here rather than looked up.
type client struct {
	base        string // http://drop.localhost:18080
	controlHost string // drop.localhost:18080
	http        *http.Client
}

func newClient(base string) *client {
	u, _ := url.Parse(base) // runSeed parsed it already
	port := u.Port()
	if port == "" {
		port = "80"
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		},
		MaxIdleConns: 4096, MaxIdleConnsPerHost: 4096, IdleConnTimeout: 90 * time.Second,
	}
	return &client{base: base, controlHost: u.Host, http: &http.Client{Transport: transport}}
}

// dropHost is the name a drop serves under, port included.
func (c *client) dropHost(slug string) string { return slug + "." + c.controlHost }

// do sends one request with a member's token. host is empty for the control plane, or a drop's
// name. It returns the status and the body, and an error only when no answer came back.
func (c *client) do(ctx context.Context, method, host, path, token, contentType string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, b, err
}

// want is do for a call that has one right answer: any other status is an error that quotes the
// start of the body, which is where the server says why.
func (c *client) want(ctx context.Context, status int, method, host, path, token, contentType string, body []byte) ([]byte, error) {
	got, b, err := c.do(ctx, method, host, path, token, contentType, body)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	if got != status {
		return nil, fmt.Errorf("%s %s answered %d, not %d: %.300s", method, path, got, status, b)
	}
	return b, nil
}

// siteFiles are the paths a published drop serves beside its page, with the size of each in bytes.
// They are the size of a small real page's parts rather than of a test fixture: a bundle, a
// stylesheet, two pictures and a data file.
var siteParts = []struct {
	path   string
	size   int
	random bool // pictures do not compress; text does
}{
	{"app.js", 150 << 10, false},
	{"style.css", 40 << 10, false},
	{"img/a.png", 200 << 10, true},
	{"img/b.png", 200 << 10, true},
	{"data.json", 10 << 10, false},
}

func siteFiles() []string {
	out := make([]string, len(siteParts))
	for i, p := range siteParts {
		out[i] = "/" + p.path
	}
	return out
}

// siteZip is one drop's upload: a page that names the drop and the parts above.
func siteZip(title string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, content []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(content)
		return err
	}
	page := "<!doctype html><html><head><title>" + title + "</title><link rel=stylesheet href=style.css></head><body><h1>" + title +
		"</h1><script src=app.js></script>" + strings.Repeat("<p>Load run content, a paragraph of ordinary length for a page.</p>\n", 280) + "</body></html>"
	if err := add("index.html", []byte(page)); err != nil {
		return nil, err
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for _, p := range siteParts {
		content := make([]byte, p.size)
		if p.random {
			for i := range content {
				content[i] = byte(rng.Uint32())
			}
		} else {
			copy(content, strings.Repeat("/* load run */ const value = 'some ordinary text';\n", p.size/50+1))
		}
		if err := add(p.path, content); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// publish uploads one drop as its owner and waits for it to be live, which is when it serves.
func (c *client) publish(ctx context.Context, token, slug, title string) error {
	body, err := siteZip(title)
	if err != nil {
		return err
	}
	b, err := c.want(ctx, http.StatusAccepted, "POST", "", "/api/v1/drops?type=site&retention=forever&slug="+slug, token, "application/zip", body)
	if err != nil {
		return err
	}
	var accepted struct {
		Deploy struct {
			ID string `json:"id"`
		} `json:"deploy"`
	}
	if err := json.Unmarshal(b, &accepted); err != nil || accepted.Deploy.ID == "" {
		return fmt.Errorf("publishing %s: no deploy id in %.200s", slug, b)
	}
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		b, err := c.want(ctx, http.StatusOK, "GET", "", "/api/v1/deploys/"+accepted.Deploy.ID+"?wait=30s", token, "", nil)
		if err != nil {
			return err
		}
		var deploy struct {
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		if err := json.Unmarshal(b, &deploy); err != nil {
			return err
		}
		switch deploy.Status {
		case "pending":
		case "live":
			return nil
		default:
			return fmt.Errorf("publishing %s ended %s: %s", slug, deploy.Status, deploy.Error)
		}
	}
	return fmt.Errorf("publishing %s did not finish in two minutes", slug)
}

// viewersOf is who is added to the nth restricted drop: count members, taken in a ring from those
// who own none of the published drops, so that no viewer is ever an owner and each of their
// requests is decided by the grant alone.
func viewersOf(n, real, members, count int) []int {
	free := members - 3*real
	out := make([]int, count)
	for i := range out {
		out[i] = 3*real + (n*count+i)%free
	}
	return out
}

// publishReal publishes the drops the run asks for on drop hosts, through the API, so each is what
// a member's upload makes: files in the bucket, a manifest, a live version. The nth public drop is
// owned by member n, the nth restricted one by member real+n and the nth data drop by 2*real+n.
func publishReal(ctx context.Context, c *client, file *SeedFile, o seedOptions) error {
	for n := range o.real {
		slug := fmt.Sprintf("load-pub-%d", n)
		if err := c.publish(ctx, file.Members[n].Token, slug, "Load public "+fmt.Sprint(n)); err != nil {
			return err
		}
		file.Public = append(file.Public, slug)
	}
	for n := range o.real {
		slug, owner := fmt.Sprintf("load-res-%d", n), file.Members[o.real+n]
		if err := c.publish(ctx, owner.Token, slug, "Load restricted "+fmt.Sprint(n)); err != nil {
			return err
		}
		if _, err := c.want(ctx, http.StatusOK, "PATCH", "", "/api/v1/drops/"+slug, owner.Token, "application/json", []byte(`{"visibility":"restricted"}`)); err != nil {
			return err
		}
		viewers := viewersOf(n, o.real, len(file.Members), o.viewers)
		for _, v := range viewers {
			body, _ := json.Marshal(map[string]string{"email": file.Members[v].Email, "role": "viewer"})
			if status, b, err := c.do(ctx, "POST", "", "/api/v1/drops/"+slug+"/people", owner.Token, "application/json", body); err != nil || status/100 != 2 {
				return fmt.Errorf("adding %s to %s: status %d: %.200s: %v", file.Members[v].Email, slug, status, b, err)
			}
		}
		file.Restricted = append(file.Restricted, SeedGranted{Slug: slug, Viewers: viewers})
	}
	for n := range o.real {
		slug, owner := fmt.Sprintf("load-data-%d", n), file.Members[2*o.real+n]
		if err := c.publish(ctx, owner.Token, slug, "Load data "+fmt.Sprint(n)); err != nil {
			return err
		}
		// The documents are written by many members, as a shared tracker's are, and so that the
		// per-member write limit is not what paces the seed.
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(seedWorkers)
		for d := range o.docs {
			g.Go(func() error {
				body, _ := json.Marshal(map[string]any{"title": fmt.Sprintf("Item %d", d), "n": d, "done": d%3 == 0})
				_, err := c.want(gctx, http.StatusCreated, "POST", c.dropHost(slug), "/_dropshelf/db/"+dataCollection,
					file.Members[(3*o.real+d)%len(file.Members)].Token, "application/json", body)
				return err
			})
		}
		if err := g.Wait(); err != nil {
			return err
		}
		file.Data = append(file.Data, SeedData{Slug: slug, Collection: dataCollection})
	}
	return nil
}

// dataCollection is the one collection every data drop keeps its documents in.
const dataCollection = "items"
