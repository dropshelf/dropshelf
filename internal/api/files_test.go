package api

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/store"
)

// seedFile stores a ready file of size bytes on the drop, uploaded by user at.
func (f *fixture) seedFile(t *testing.T, slugName, id, user string, size int64, at time.Time) {
	t.Helper()
	ctx := context.Background()
	d, err := f.st.Drops().GetBySlug(ctx, slugName)
	require.NoError(t, err)
	require.NoError(t, f.st.Files().Reserve(ctx, &store.File{DropID: d.ID, ID: id, Name: id + ".png", ContentType: "image/png",
		Size: size, Status: store.FilePending, CreatedBy: user, CreatedAt: at}, 1<<30))
	require.NoError(t, f.bl.Put(ctx, deploy.FileKey(d.ID, id), bytes.NewReader(make([]byte, size)), size, blob.PutOptions{}))
	require.NoError(t, f.st.Files().MarkReady(ctx, d.ID, id, strings.Repeat("0", 64)))
}

func TestDropFilesForOwnersAndEditors(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t).withFiles()
	f.users["carol"] = &auth.Principal{UserID: "CAROL", Email: "carol@example.com", Name: "Carol", Kind: auth.KindSession}
	f.deployDrop(t, "alice", "lunch")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/lunch", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	f.grant(t, "lunch", "bob@example.com", store.RoleEditor)
	f.seedFile(t, "lunch", "01AAAAAAAAAAAAAAAAAAAAAAAA", "BOB", 10, f.now)
	f.seedFile(t, "lunch", "01BBBBBBBBBBBBBBBBBBBBBBBB", "ALICE", 20, f.now.Add(time.Second))
	f.seedFile(t, "lunch", "01CCCCCCCCCCCCCCCCCCCCCCCC", "BOB", 30, f.now.Add(2*time.Second))
	f.deps.Instance.Platform.Files.Limits.MaxBytesPerDrop = 1000
	d, err := f.st.Drops().GetBySlug(ctx, "lunch")
	require.NoError(t, err)

	var next string
	for _, who := range []string{"alice", "bob", "admin"} {
		rr, body := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/files?limit=2", user: who})
		require.Equal(t, http.StatusOK, rr.Code, who)
		items := body["items"].([]any)
		require.Len(t, items, 2, who)
		require.Equal(t, "01CCCCCCCCCCCCCCCCCCCCCCCC", items[0].(map[string]any)["id"], "newest first")
		require.Equal(t, "/_dropshelf/files/01CCCCCCCCCCCCCCCCCCCCCCCC", items[0].(map[string]any)["url"])
		require.NotNil(t, body["next"])
		next = body["next"].(string)
		usage := body["usage"].(map[string]any)
		require.EqualValues(t, 60, usage["usedBytes"])
		require.EqualValues(t, 1000, usage["maxBytes"], "the instance's limit")
		require.EqualValues(t, 25<<20, usage["maxFileBytes"])
	}
	rr, body := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/files?limit=2&after=" + next, user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Len(t, body["items"].([]any), 1)
	require.Nil(t, body["next"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/files?limit=101", user: "alice"})
	require.Equal(t, http.StatusBadRequest, rr.Code)

	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "CAROL", Email: "carol@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	f.grant(t, "lunch", "carol@example.com", store.RoleViewer)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/files", user: "carol"})
	require.Equal(t, http.StatusForbidden, rr.Code, "a viewer")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/files/01AAAAAAAAAAAAAAAAAAAAAAAA", user: "carol"})
	require.Equal(t, http.StatusForbidden, rr.Code, "a viewer")
	delete(f.users, "carol")
	f.users["dave"] = &auth.Principal{UserID: "DAVE", Email: "dave@example.com", Name: "Dave", Kind: auth.KindSession}
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/files", user: "dave"})
	require.Equal(t, http.StatusNotFound, rr.Code, "a stranger")

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/files/01AAAAAAAAAAAAAAAAAAAAAAAA", user: "bob"})
	require.Equal(t, http.StatusNoContent, rr.Code, "an editor")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/files/01BBBBBBBBBBBBBBBBBBBBBBBB", user: "alice"})
	require.Equal(t, http.StatusNoContent, rr.Code, "the owner")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/files/01BBBBBBBBBBBBBBBBBBBBBBBB", user: "alice"})
	require.Equal(t, http.StatusNotFound, rr.Code, "twice")
	used, err := f.st.Files().Usage(ctx, d.ID)
	require.NoError(t, err)
	require.EqualValues(t, 30, used)
	_, err = f.bl.Head(ctx, deploy.FileKey(d.ID, "01AAAAAAAAAAAAAAAAAAAAAAAA"))
	require.ErrorIs(t, err, blob.ErrNotFound, "the object is gone")
}

func TestDropFilesAreOffWithTheSwitch(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "lunch")
	for _, c := range []call{{method: "GET", path: "/api/v1/drops/lunch/files", user: "alice"}, {method: "DELETE", path: "/api/v1/drops/lunch/files/x", user: "alice"}} {
		rr, _ := f.do(t, c)
		require.Equal(t, http.StatusNotFound, rr.Code)
		require.Contains(t, rr.Body.String(), "this instance does not enable file uploads")
	}
}

// TestDeleteDropFileTakesOnlyReadyFilesOfThatDrop: a pending upload's reservation is not the
// dashboard's to release, and a file id of another drop is an unknown id here.
func TestDeleteDropFileTakesOnlyReadyFilesOfThatDrop(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t).withFiles()
	f.deployDrop(t, "alice", "lunch")
	f.deployDrop(t, "alice", "other")
	f.seedFile(t, "other", "01OTHEROTHEROTHEROTHEROTHE", "ALICE", 10, f.now)
	d, err := f.st.Drops().GetBySlug(ctx, "lunch")
	require.NoError(t, err)
	require.NoError(t, f.st.Files().Reserve(ctx, &store.File{DropID: d.ID, ID: "01PENDINGPENDINGPENDINGPEN", Name: "p", ContentType: "image/png",
		Size: 5, Status: store.FilePending, CreatedBy: "ALICE", CreatedAt: f.now}, 1<<30))

	rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/files/01PENDINGPENDINGPENDINGPEN", user: "alice"})
	require.Equal(t, http.StatusNotFound, rr.Code, "a pending upload")
	used, err := f.st.Files().Usage(ctx, d.ID)
	require.NoError(t, err)
	require.EqualValues(t, 5, used, "its reservation stands")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/files/01OTHEROTHEROTHEROTHEROTHE", user: "alice"})
	require.Equal(t, http.StatusNotFound, rr.Code, "another drop's file")
	o, err := f.st.Drops().GetBySlug(ctx, "other")
	require.NoError(t, err)
	_, err = f.st.Files().Get(ctx, o.ID, "01OTHEROTHEROTHEROTHEROTHE")
	require.NoError(t, err, "untouched")
}

// withFiles turns file uploads on in the fixture's instance with the shipped defaults, and gives the
// database a byte cap, so the limits routes have defaults to report.
func (f *fixture) withFiles() *fixture {
	f.deps.Instance.Platform.Files = PlatformFilesRepr{Enabled: true, Limits: &PlatformFilesLimitsRepr{MaxFileBytes: 25 << 20, MaxBytesPerDrop: 500 << 20, WritesPerMinutePerMember: 30}}
	f.deps.Instance.Platform.DB.Limits.MaxBytesPerDrop = 64 << 20
	f.h = New(f.deps)
	return f
}
