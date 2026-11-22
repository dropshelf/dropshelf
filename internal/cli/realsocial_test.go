package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The people side of the CLI against the real server: comments read, answered and resolved by
// number, push --resolve closing change requests once their fix is live, share as the dashboard's
// Who can view, and a sign-in in the browser through the instance's own consent page. Each is checked
// through the CLI and the public API, as the rest of the real-server tests are.

// realComment is a top-level comment as the API answers it.
type realComment struct {
	ID            string `json:"id"`
	Number        *int   `json:"number"`
	Body          string `json:"body"`
	ChangeRequest bool   `json:"changeRequest"`
	Resolved      *struct {
		By struct{ Email string } `json:"by"`
	} `json:"resolved"`
	Replies []struct {
		Body   string                 `json:"body"`
		Author struct{ Email string } `json:"author"`
	} `json:"replies"`
}

// comment posts a top-level comment as the member holding tok and answers its number. anchor is the
// pin's JSON, or empty for none.
func (s *realServer) comment(tok, slug, body string, changeRequest bool, anchor string) int {
	s.t.Helper()
	payload := fmt.Sprintf(`{"body":%q,"changeRequest":%t`, body, changeRequest)
	if anchor != "" {
		payload += `,"anchor":` + anchor
	}
	status, b := s.do(tok, "POST", s.URL+"/api/v1/drops/"+slug+"/comments", "application/json", []byte(payload+"}"))
	require.Equal(s.t, http.StatusCreated, status, string(b))
	var c realComment
	require.NoError(s.t, json.Unmarshal(b, &c))
	require.NotNil(s.t, c.Number, "a top-level comment has a number")
	return *c.Number
}

// comments is every top-level comment on the drop, by number.
func (s *realServer) comments(tok, slug string) map[int]realComment {
	s.t.Helper()
	status, b := s.do(tok, "GET", s.URL+"/api/v1/drops/"+slug+"/comments?limit=100", "", nil)
	require.Equal(s.t, http.StatusOK, status, string(b))
	var page struct {
		Items []realComment `json:"items"`
	}
	require.NoError(s.t, json.Unmarshal(b, &page))
	out := map[int]realComment{}
	for _, c := range page.Items {
		if c.Number != nil {
			out[*c.Number] = c
		}
	}
	return out
}

// makePublic opens the drop to every member, so others can comment on it.
func (s *realServer) makePublic(owner, slug string) {
	s.t.Helper()
	status, b := s.do(owner, "PATCH", s.URL+"/api/v1/drops/"+slug, "application/json", []byte(`{"visibility":"public"}`))
	require.Equal(s.t, http.StatusOK, status, string(b))
}

const headingPin = `{"path":"/","selector":"h1","tag":"h1","text":"Team lunch","box":{"x":0.1,"y":20,"w":0.5,"h":40},"width":900}`

func TestRealCommentsListAnswerAndResolveByNumber(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "<h1>Team lunch</h1>"})
	s.makePublic(s.alice(), "lunch")
	bob := s.bob()
	chat := s.comment(bob, "lunch", "Looks good.", false, "")
	heading := s.comment(bob, "lunch", "Say which Friday.", true, headingPin)
	menu := s.comment(bob, "lunch", "Add the vegetarian option.", true, "")
	require.Equal(t, []int{1, 2, 3}, []int{chat, heading, menu}, "numbers count from 1 on each drop")

	a := newTEnv(t)
	s.signIn(a, s.alice())

	// The open change requests, newest first, with the pin in words; conversation is left out.
	require.Equal(t, ExitOK, a.run("comments", "-d", "lunch"), a.err.String())
	out := a.out.String()
	require.Less(t, strings.Index(out, "#3"), strings.Index(out, "#2"), out)
	require.Contains(t, out, `on /, the heading "Team lunch"`)
	require.Contains(t, out, "2 open change requests on lunch.")
	require.NotContains(t, out, "Looks good.")

	require.Equal(t, ExitOK, a.run("comments", "-d", "lunch", "--all", "--json"), a.err.String())
	var all []realComment
	require.NoError(t, json.Unmarshal(a.out.Bytes(), &all))
	require.Len(t, all, 3)

	// A reply that also resolves: both land, and the person who asked sees them.
	require.Equal(t, ExitOK, a.run("comments", "-d", "lunch", "reply", "#2", "Friday the 20th, in v2.", "--resolve"), a.err.String())
	require.Contains(t, a.out.String(), "Replied to #2 and resolved it.")
	got := s.comments(bob, "lunch")
	require.NotNil(t, got[2].Resolved)
	require.Equal(t, "alice@example.com", got[2].Resolved.By.Email)
	require.Len(t, got[2].Replies, 1)
	require.Equal(t, "Friday the 20th, in v2.", got[2].Replies[0].Body)

	// Refusals change nothing and say why.
	require.Equal(t, ExitUsage, a.run("comments", "-d", "lunch", "resolve", "1,3"))
	require.Contains(t, a.err.String(), "#1 is not a change request")
	require.Contains(t, a.err.String(), "nothing was changed")
	require.Nil(t, s.comments(bob, "lunch")[3].Resolved, "#3 stays open when the batch is refused")
	require.Equal(t, ExitUsage, a.run("comments", "-d", "lunch", "resolve", "9"))
	require.Contains(t, a.err.String(), "there is no comment #9 on lunch")

	require.Equal(t, ExitOK, a.run("comments", "-d", "lunch", "resolve", "3"), a.err.String())
	require.NotNil(t, s.comments(bob, "lunch")[3].Resolved)
	require.Equal(t, ExitOK, a.run("comments", "-d", "lunch", "resolve", "3", "--reopen"), a.err.String())
	require.Contains(t, a.out.String(), "Reopened #3.")
	require.Nil(t, s.comments(bob, "lunch")[3].Resolved)

	// A deleted comment's number is not given again.
	status, b := s.do(bob, "DELETE", s.URL+"/api/v1/drops/lunch/comments/"+got[1].ID, "", nil)
	require.Equal(t, http.StatusNoContent, status, string(b))
	require.Equal(t, 4, s.comment(bob, "lunch", "One more thing.", false, ""))
}

func TestRealPushResolveClosesRequestsOnceTheFixIsLive(t *testing.T) {
	s := newRealServer(t)
	a := newTEnv(t)
	s.signIn(a, s.alice())
	realFiles(t, a.dir, map[string]string{"index.html": "<h1>Lunch</h1>"})
	require.Equal(t, ExitOK, a.run("push", "--type", "site", "--slug", "fixes"), a.err.String())
	s.makePublic(s.alice(), "fixes")
	bob := s.bob()
	title := s.comment(bob, "fixes", "The title is too short.", true, "")
	date := s.comment(bob, "fixes", "Add the date.", true, "")

	// The fix goes live with the push: answered and resolved at once.
	realFiles(t, a.dir, map[string]string{"index.html": "<h1>Team lunch</h1>"})
	require.Equal(t, ExitOK, a.run("push", "--publish", "--resolve", fmt.Sprint(title)), a.err.String())
	require.Contains(t, a.out.String(), "1 open change request on fixes: dropshelf comments shows it.")
	got := s.comments(bob, "fixes")
	require.NotNil(t, got[title].Resolved)
	require.Len(t, got[title].Replies, 1, "the version that fixed it is said in a reply")

	// The fix is a draft: nothing is resolved until it is published, and status says so.
	realFiles(t, a.dir, map[string]string{"index.html": "<h1>Team lunch, Friday</h1>"})
	require.Equal(t, ExitOK, a.run("push", "--resolve", fmt.Sprint(date)), a.err.String())
	require.Nil(t, s.comments(bob, "fixes")[date].Resolved, "a draft resolves nothing")
	require.Equal(t, ExitOK, a.run("status"), a.err.String())
	require.Contains(t, a.out.String(), fmt.Sprintf("#%d will be resolved when this folder's next version goes live.", date))

	require.Equal(t, ExitOK, a.run("publish"), a.err.String())
	got = s.comments(bob, "fixes")
	require.NotNil(t, got[date].Resolved, "publishing the draft resolves what it fixes")
	require.Len(t, got[date].Replies, 1)

	// Caught up once: a later status answers nothing twice.
	require.Equal(t, ExitOK, a.run("status"), a.err.String())
	require.NotContains(t, a.out.String(), "will be resolved")
	require.Len(t, s.comments(bob, "fixes")[date].Replies, 1)
}

func TestRealShareIsWhoCanView(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "plans", map[string]string{"index.html": "plans"})
	bob := s.bob()
	a := newTEnv(t)
	s.signIn(a, s.alice())

	require.Equal(t, ExitOK, a.run("share", "-d", "plans", "--visibility", "restricted", "bob@example.com"), a.err.String())
	require.Contains(t, a.out.String(), "plans is Restricted: only the people below, and admins, can open it.")
	require.Contains(t, a.err.String(), "Shared plans with bob@example.com (Can view).")
	require.Equal(t, "plans", s.page(bob, "plans", "/"), "a viewer opens the drop")

	require.Equal(t, ExitOK, a.run("share", "-d", "plans", "bob@example.com", "--can", "edit"), a.err.String())
	require.Equal(t, ExitOK, a.run("share", "-d", "plans", "bob@example.com"), a.err.String())
	require.Contains(t, a.err.String(), "(Can edit)", "sharing again keeps the role")
	require.Equal(t, ExitOK, a.run("share", "-d", "plans", "--json"), a.err.String())
	var panel struct {
		Visibility string
		People     []struct{ Email, Role string }
	}
	require.NoError(t, json.Unmarshal(a.out.Bytes(), &panel))
	require.Equal(t, "restricted", panel.Visibility)
	require.Len(t, panel.People, 1)
	require.Equal(t, "editor", panel.People[0].Role)

	// Only the owner or an admin changes who has access; an editor is told so.
	b := newTEnv(t)
	s.signIn(b, bob)
	require.Equal(t, ExitFailure, b.run("share", "-d", "plans", "carol@example.com"))
	require.Contains(t, b.err.String(), "only the owner or an admin can change who has access to plans.")

	require.Equal(t, ExitOK, a.run("share", "-d", "plans", "--remove", "bob@example.com"), a.err.String())
	require.Contains(t, a.err.String(), "Stopped sharing plans with bob@example.com.")
	status, _ := s.do(bob, "GET", s.dropURL("plans")+"/", "", nil)
	require.NotEqual(t, http.StatusOK, status, "a member no longer shared with cannot open a restricted drop")
}

// browser is a person's browser: it keeps cookies, sends the instance's hosts to the real server and
// every other host (the organization's sign-in, the CLI's loopback) where it is.
func (s *realServer) browser() *http.Client {
	jar, err := cookiejar.New(nil)
	require.NoError(s.t, err)
	instance := s.HTTP.Transport.(*http.Transport).DialContext
	direct := (&net.Dialer{}).DialContext
	return &http.Client{Jar: jar, Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		if host == realDomain || strings.HasSuffix(host, "."+realDomain) {
			return instance(ctx, network, addr)
		}
		return direct(ctx, network, addr)
	}}}
}

var requestField = regexp.MustCompile(`name="request" value="([^"]+)"`)

func TestRealBrowserSignInApprovesOnTheConsentPage(t *testing.T) {
	s := newRealServer(t)
	s.iss.Sub = "carol-sub"
	s.iss.Claims = map[string]any{"email": "carol@example.com", "email_verified": true, "name": "Carol"}
	br := s.browser()
	var consent, callback string
	e := newTEnv(t)
	e.http = s.HTTP
	// The person's browser: the instance signs them in through the organization, shows the consent
	// page, they approve, and the instance sends the browser back to the CLI's loopback.
	e.browser = func(u string) error {
		res, err := br.Get(u)
		if err != nil {
			return err
		}
		page, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		consent = string(page)
		m := requestField.FindStringSubmatch(consent)
		if m == nil {
			return fmt.Errorf("no consent form at %s (%d): %s", res.Request.URL, res.StatusCode, consent)
		}
		req, err := http.NewRequest("POST", s.URL+"/oauth/authorize", strings.NewReader(url.Values{"request": {m[1]}, "decision": {"approve"}}.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", s.URL)
		res, err = br.Do(req)
		if err != nil {
			return err
		}
		page, _ = io.ReadAll(res.Body)
		_ = res.Body.Close()
		callback = string(page)
		return nil
	}
	require.Equal(t, ExitOK, e.run("login", s.URL, "--skills", "no"), e.err.String())
	require.Contains(t, e.out.String(), "Signed in to "+s.URL+" as Carol <carol@example.com>.")

	require.Contains(t, consent, "Allow dropshelf")
	require.Contains(t, consent, "<strong>carol@example.com</strong>")
	require.Contains(t, consent, "The approval goes to an app on this computer")
	require.Contains(t, callback, "Back to the terminal")
	require.Contains(t, callback, "You can close this tab; the terminal finishes signing in.")

	// The sign-in works for the CLI's commands, and is listed where it can be signed out.
	require.Equal(t, ExitOK, e.run("whoami"), e.err.String())
	require.Contains(t, e.out.String(), "carol@example.com")
	require.Equal(t, ExitOK, e.run("logout"), e.err.String())
	require.Equal(t, ExitSignIn, e.run("whoami"))
}

// db share lets every member who can open the drop change a collection's documents on its page,
// and --off gives them back to their creators.
func TestRealDbShare(t *testing.T) {
	s := newRealServer(t)
	alice, bob := s.alice(), s.bob()
	s.addDrop(alice, "lunch", map[string]string{"index.html": "<h1>Release</h1>"})
	s.makePublic(alice, "lunch")
	status, b := s.do(alice, "POST", s.dropURL("lunch")+"/_dropshelf/db/items", "application/json", []byte(`{"text":"Tag the release"}`))
	require.Equal(t, http.StatusCreated, status, string(b))
	var doc struct{ ID string }
	require.NoError(t, json.Unmarshal(b, &doc))
	tick := func() int {
		t.Helper()
		status, _ := s.do(bob, "PATCH", s.dropURL("lunch")+"/_dropshelf/db/items/"+doc.ID, "application/json", []byte(`{"done":true}`))
		return status
	}
	require.Equal(t, http.StatusForbidden, tick(), "another member's document, by default")

	e := newTEnv(t)
	s.signIn(e, alice)
	require.Equal(t, ExitOK, e.run("db", "share", "items", "-d", "lunch"), e.err.String())
	require.Equal(t, "items is shared: anyone who can open lunch can change and delete its documents. A document under a member's own id stays theirs.\n", e.out.String())
	require.Equal(t, http.StatusOK, tick(), "a shared collection")
	require.Equal(t, ExitOK, e.run("db", "-d", "lunch"), e.err.String())
	require.Regexp(t, `COLLECTION\s+DOCS\s+BYTES\s+SHARED\nitems\s+1\s+\d+\s+yes\n`, e.out.String())
	require.Equal(t, ExitOK, e.run("db", "-d", "lunch", "--json"), e.err.String())
	require.Contains(t, e.out.String(), `"shared": true`)

	require.Equal(t, ExitOK, e.run("db", "share", "items", "--off", "-d", "lunch", "--json"), e.err.String())
	require.JSONEq(t, `{"slug":"lunch","collection":"items","shared":false}`, e.out.String())
	require.Equal(t, http.StatusForbidden, tick(), "the creator's again")

	viewer := newTEnv(t)
	s.signIn(viewer, bob)
	require.NotEqual(t, ExitOK, viewer.run("db", "share", "items", "-d", "lunch"), "only the drop's editors set the rule")
	require.Equal(t, ExitUsage, e.run("db", "share", "-d", "lunch"))
}
