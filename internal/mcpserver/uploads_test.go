package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/api"
	"github.com/dropshelf/dropshelf/internal/store"
)

// TestAnAgentUploadsWithATicketAndPublishes is the fast path end to end: create_upload once the site
// is built, the zip sent the way the returned command sends it, and publish_version straight after,
// while the upload may still be writing.
func TestAnAgentUploadsWithATicketAndPublishes(t *testing.T) {
	h := newHarness(t)
	s := h.session(t, "alice")
	res := call(t, s, "create_upload", map[string]any{"slug": "fast", "retention": "30d", "note": "First", "type": "site"})
	require.False(t, res.IsError, text(res))
	out := res.StructuredContent.(map[string]any)
	ticket := out["ticket"].(string)
	require.True(t, strings.HasPrefix(ticket, "odu_"))
	require.Equal(t, true, out["newDrop"])
	command := out["command"].(string)
	require.Contains(t, command, "cd SITE_DIR && zip -qr - . -x '.*' -x '*/.*' | curl", "dotfiles such as .git and .env stay out")
	require.Contains(t, command, `"https://drop.example.com/api/v1/uploads"`)
	require.Contains(t, command, `"X-Dropshelf-Upload: `+ticket+`"`)
	require.Contains(t, command, "--data-binary @-")
	require.Contains(t, out["next"], "publish_version")
	require.Contains(t, text(res), command, "the text carries the command too, for a host that shows only text")

	// The upload is held where a real one spends its time, so publish_version provably meets it
	// pending and has to wait rather than happening to arrive after it finished.
	release := h.held.Hold("")
	version := h.uploadWithTicket(t, ticket, map[string]string{"index.html": "<h1>fast</h1>"})
	require.Equal(t, 1, version)
	done := make(chan *mcp.CallToolResult, 1)
	go func() { done <- call(t, s, "publish_version", map[string]any{"slug": "fast", "version": version}) }()
	select {
	case res := <-done:
		t.Fatalf("publish_version answered while the upload was still running: %s", text(res))
	case <-time.After(300 * time.Millisecond):
	}
	release()
	res = <-done
	require.False(t, res.IsError, text(res))
	drop, err := h.st.Drops().GetBySlug(context.Background(), "fast")
	require.NoError(t, err)
	require.NotNil(t, drop.CurrentDeployID, "live after publish_version")
	deps, err := h.st.Deploys().ListByDrop(context.Background(), drop.ID)
	require.NoError(t, err)
	require.Equal(t, "mcp", deps[0].Source, "a ticket asked for through MCP records its upload as an MCP deploy")
	require.Equal(t, store.DeployLive, deps[0].Status)
}

// uploadWithTicket sends a zip the way the issued command does and answers the version it made.
func (h *harness) uploadWithTicket(t *testing.T, ticket string, files map[string]string) int {
	t.Helper()
	req := httptest.NewRequest("POST", "https://drop.example.com"+api.UploadPath, bytes.NewReader(zipBytes(t, files)))
	req.Header.Set(api.UploadTicketHeader, ticket)
	req.Header.Set("Content-Type", "application/zip")
	rr := httptest.NewRecorder()
	h.api.ServeHTTP(rr, req)
	require.Equal(t, 202, rr.Code, rr.Body.String())
	var accepted struct {
		Deploy struct {
			Version int `json:"version"`
		} `json:"deploy"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &accepted))
	return accepted.Deploy.Version
}

// An upload that fails while publish_version waits on it is refused with the API's own reason, not
// published and not reported as a success. The drop already exists, so the failed version stays in
// its history for the publish to meet, and the live one stays live.
func TestPublishVersionReportsAnUploadThatFailedWhileItWaited(t *testing.T) {
	h := newHarness(t)
	s := h.session(t, "alice")
	res := call(t, s, "create_upload", map[string]any{"slug": "doomed", "note": "First", "type": "site"})
	require.False(t, res.IsError, text(res))
	v1 := h.uploadWithTicket(t, res.StructuredContent.(map[string]any)["ticket"].(string), map[string]string{"index.html": "v1"})
	res = call(t, s, "publish_version", map[string]any{"slug": "doomed", "version": v1})
	require.False(t, res.IsError, text(res))

	res = call(t, s, "create_upload", map[string]any{"slug": "doomed", "note": "Second", "base": liveVersionID(t, h, "doomed")})
	require.False(t, res.IsError, text(res))
	release := h.held.Hold("")
	h.held.Fail(errors.New("disk full"), "")
	v2 := h.uploadWithTicket(t, res.StructuredContent.(map[string]any)["ticket"].(string), map[string]string{"index.html": "v2"})
	done := make(chan *mcp.CallToolResult, 1)
	go func() { done <- call(t, s, "publish_version", map[string]any{"slug": "doomed", "version": v2}) }()
	select {
	case res := <-done:
		t.Fatalf("publish_version answered while the upload was still running: %s", text(res))
	case <-time.After(300 * time.Millisecond):
	}
	release()
	res = <-done
	require.True(t, res.IsError, text(res))
	require.Contains(t, text(res), "v2 of doomed failed to upload", "the agent is told its upload failed, not that it picked a wrong version")

	drop, err := h.st.Drops().GetBySlug(context.Background(), "doomed")
	require.NoError(t, err)
	live, err := h.st.Deploys().Get(context.Background(), *drop.CurrentDeployID)
	require.NoError(t, err)
	require.Equal(t, v1, live.Version, "the version that was live stays live")
}

// A ticket for a name that is not the caller's is refused the way write_drop_files refuses it, with free
// alternatives, before anything is uploaded.
func TestCreateUploadRefusesATakenName(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "bob", "bobs", map[string]string{"index.html": "x"})
	s := h.session(t, "alice")
	res := call(t, s, "create_upload", map[string]any{"slug": "bobs", "note": "Mine", "type": "site"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "bobs")
	sc, _ := res.StructuredContent.(map[string]any)
	require.NotEmpty(t, sc["suggestions"], "%v", sc)
}
