package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
)

// pngBytes is a real one-pixel PNG, so a sniff of it answers image/png.
func pngBytes(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.String()
}

// jpegBytes is a real one-pixel JPEG. It exists so that the wrong-declared-type cases can be built
// from two images rather than from an image and a string: a PNG declared as JPEG is refused because
// the bytes disagree with the header, not because the body happens not to be an image at all.
func jpegBytes(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{B: 255, A: 255})
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, nil))
	return buf.String()
}

// webpBytes is a RIFF container whose fourcc says WEBP and whose first chunk says VP8, which is what
// http.DetectContentType matches on. Go has no WebP encoder in its standard library, and the handler
// decodes nothing: what it asserts is that the bytes are what the header claims, so a container that
// sniffs as image/webp is exactly the input under test.
func webpBytes(t *testing.T) string {
	t.Helper()
	payload := []byte("VP8 \x00\x00\x00\x00frame")
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, uint32(4+len(payload))))
	buf.WriteString("WEBP")
	buf.Write(payload)
	require.Equal(t, "image/webp", http.DetectContentType(buf.Bytes()), "the premise: these bytes sniff as webp")
	return buf.String()
}

// serve drives one request against a handler other than the fixture's own, for the two tests that
// rebuild it with a different cap.
func serve(t *testing.T, h http.Handler, method, path, user, contentType string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, origin+path, body)
	req.Header.Set("X-Test-User", user)
	req.Header.Set("Origin", origin)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// TestProfileAndDrops covers the read half: a member's profile, the drops under it, and the rule that
// both are answered under the visibility of whoever asked rather than of whoever is being looked at.
func TestProfileAndDrops(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "pub")
	f.deployDrop(t, "alice", "hidden")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/hidden", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code)

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/users/ALICE", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "ALICE", out["id"])
	require.Equal(t, "alice@example.com", out["email"])
	require.Equal(t, "", out["bio"])
	require.Nil(t, out["avatarUrl"])
	require.NotEmpty(t, out["createdAt"])
	require.Equal(t, float64(1), out["dropCount"], "counts only what bob may see")
	require.Equal(t, false, out["admin"])

	// Whether a member runs the instance is said on their profile to everyone, so people know whom to ask.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ADMIN", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, true, out["admin"])

	// The list and the count have to agree, and the drop alice hid has to be absent from bob's by
	// name: a count of one could otherwise be the private drop and the public one missing.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE/drops", user: "bob"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, []string{"pub"}, slugsOf(out), "the private drop is not bob's to see")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE/drops", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.ElementsMatch(t, []string{"pub", "hidden"}, slugsOf(out), "the owner sees both")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, float64(2), out["dropCount"])

	// An admin sees every drop, which is the other branch of the same filter.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE/drops", user: "admin"})
	require.Equal(t, 200, rr.Code)
	require.ElementsMatch(t, []string{"pub", "hidden"}, slugsOf(out))
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE", user: "admin"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, float64(2), out["dropCount"])

	// A restricted drop the asker has been invited to is theirs to see, which is the third arm of the
	// clause and the one a filter written as "public or mine" would still pass the other two cases of.
	f.deployDrop(t, "alice", "shared")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/shared", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code)
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE/drops", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, []string{"pub"}, slugsOf(out), "restricted without a grant is not visible")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/shared/people", user: "alice", body: `{"email":"bob@example.com"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE/drops", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.ElementsMatch(t, []string{"pub", "shared"}, slugsOf(out), "the grant opens it")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, float64(2), out["dropCount"], "the count follows the list")

	// A user that does not exist is a 404 and not an empty profile, and its drop list is a 404 rather
	// than an empty page, which would read as "that member has no drops".
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/NOBODY", user: "bob"})
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	require.Nil(t, out["id"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/users/NOBODY/drops", user: "bob"})
	require.Equal(t, 404, rr.Code)

	// Both reads need a credential.
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE", user: "nobody"})
	require.Equal(t, 401, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE/drops", user: "nobody"})
	require.Equal(t, 401, rr.Code)

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE/drops?limit=0", user: "bob"})
	require.Equal(t, 400, rr.Code)
}

// slugsOf reads the slugs out of a drop page, so an assertion names the drops rather than counting
// them: a count alone cannot tell the wrong drop from the right one.
func slugsOf(out map[string]any) []string {
	items, _ := out["items"].([]any)
	slugs := make([]string, 0, len(items))
	for _, it := range items {
		m, _ := it.(map[string]any)
		s, _ := m["slug"].(string)
		slugs = append(slugs, s)
	}
	return slugs
}

// TestBio covers the bio: trimming, the byte cap at its exact boundary, and the shape of body that
// the cap and the reader above it disagree about if the reader is sized in wire bytes.
func TestBio(t *testing.T) {
	f := newFixture(t)
	max := f.deps.MaxBioBytes
	require.Equal(t, 1024, max, "the premise of the boundary cases below")

	rr, out := f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "alice", body: `{"bio":"  I make dashboards.  "}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "I make dashboards.", out["bio"])
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "I make dashboards.", out["bio"], "it is stored, not just echoed")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "I make dashboards.", out["bio"], "and it is public")

	// ASCII at the boundary: the cap admits a bio of exactly max bytes and refuses one byte more.
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "alice", body: `{"bio":"` + strings.Repeat("x", max) + `"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Len(t, out["bio"], max)
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "alice", body: `{"bio":"` + strings.Repeat("x", max+1) + `"}`})
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "Bio too long", out["title"])

	// The case the request reader has to be sized for. Norwegian text is two bytes a character, and a
	// client that escapes everything outside ASCII, which Python's json.dumps does by default, sends
	// six wire bytes for each of those two. A bio of exactly max bytes is then six times max on the
	// wire, and a reader bounded by the cap itself would cut the string in half: the client would be
	// told its JSON was malformed when the only thing wrong was the reader. The title separates the
	// two refusals, so this cannot pass by being refused for the other reason.
	// The escape is assembled from its two halves so that nothing in an editor or a generator can
	// quietly turn it back into the character it stands for, which would make this case a plain
	// UTF-8 body and prove nothing about the reader.
	escape := `\` + "u00f8"
	require.Len(t, escape, 6)
	escaped := strings.Repeat(escape, max/2) // 512 x o-slash, two decoded bytes each, exactly max
	require.Len(t, escaped, max*3, "the premise: six wire bytes stand for each two decoded ones")
	escapedBody := `{"bio":"` + escaped + `"}`
	require.Greater(t, len(escapedBody), max+textEnvelopeBytes,
		"the premise: a reader sized by the cap plus an envelope would truncate this body")
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "alice", body: escapedBody})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, strings.Repeat("ø", max/2), out["bio"])
	require.Len(t, out["bio"], max, "exactly at the cap, counted in bytes")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, strings.Repeat("ø", max/2), out["bio"], "and it survives the round trip")

	// One character more is 1026 bytes, and it is refused by the cap rather than by the reader.
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "alice", body: `{"bio":"` + escaped + escape + `"}`})
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "Bio too long", out["title"], "the cap refused it, not the reader")

	// Surrounding space is trimmed before the cap is applied, so a bio that only exceeds it by its
	// whitespace is accepted.
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "alice", body: `{"bio":"   ` + strings.Repeat("y", max) + `   "}`})
	require.Equal(t, 200, rr.Code)
	require.Len(t, out["bio"], max)

	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "alice", body: `{}`})
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "Invalid body", out["title"], "a missing bio is not an empty one")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "alice", body: `{"bio":`})
	require.Equal(t, 400, rr.Code)

	// A NUL is refused by a Postgres text column, so a bio carrying one would leave the handler as a
	// 500 rather than as the 400 every other bad body gets.
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "alice", body: `{"bio":"a` + `\u0000` + `b"}`})
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "Invalid bio", out["title"])

	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "alice", body: `{"bio":""}`})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "", out["bio"], "clearing it is allowed")

	// The write is the caller's own and nobody else's: bob patching changes bob.
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "bob", body: `{"bio":"bob here"}`})
	require.Equal(t, 200, rr.Code)
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "", out["bio"])
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/me", user: "nobody", body: `{"bio":"x"}`})
	require.Equal(t, 401, rr.Code)
}

// TestAvatarRoundTrip is the upload, the serve and the removal.
func TestAvatarRoundTrip(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// The key is pinned literally, not through the function under test: it is one object per member
	// at a fixed address, which is what makes a replacement an overwrite and a fixed key need no
	// cleanup pass.
	require.Equal(t, "users/ALICE/avatar", AvatarKey("ALICE"))

	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/users/ALICE/avatar", user: "bob"})
	require.Equal(t, 404, rr.Code, "no picture uploaded")

	body := pngBytes(t)
	rr, out := f.do(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: body, contentType: "image/png"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	url, _ := out["avatarUrl"].(string)
	require.True(t, strings.HasPrefix(url, "/api/v1/users/ALICE/avatar?v="), url)

	// The picture is another member's to see, and the headers that make that safe are asserted with
	// it: private is what stops a shared cache handing one member's picture to another, and nosniff
	// with the stored type is what stops a browser deciding for itself what the bytes are.
	rr, _ = f.do(t, call{method: "GET", path: url, user: "bob"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "image/png", rr.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "inline", rr.Header().Get("Content-Disposition"))
	require.Equal(t, "private, max-age=31536000", rr.Header().Get("Cache-Control"))
	require.Contains(t, rr.Header().Get("Cache-Control"), "private", "a shared cache must never store one member's picture")
	require.Equal(t, body, rr.Body.String(), "the bytes come back unchanged")

	etag := rr.Header().Get("ETag")
	require.NotEmpty(t, etag)
	rr, _ = f.doWithHeaders(t, call{method: "GET", path: url, user: "bob"}, map[string]string{"If-None-Match": etag})
	require.Equal(t, 304, rr.Code)
	require.Equal(t, "private, max-age=31536000", rr.Header().Get("Cache-Control"), "the 304 carries the caching rules too")
	require.Empty(t, rr.Body.String())
	rr, _ = f.doWithHeaders(t, call{method: "GET", path: url, user: "bob"}, map[string]string{"If-None-Match": `"other"`})
	require.Equal(t, 200, rr.Code, "a stale validator gets the bytes")

	// The route is a member's, not the internet's.
	rr, _ = f.do(t, call{method: "GET", path: url, user: "nobody"})
	require.Equal(t, 401, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE/avatar", user: "nobody"})
	require.Equal(t, 401, rr.Code)

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, url, out["avatarUrl"], "the profile points at the same address")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, url, out["avatarUrl"])

	// A replacement is a new address, which is what makes the year-long cache safe. It is the same
	// object key, so nothing accumulates in the bucket.
	rr, out = f.do(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: jpegBytes(t), contentType: "image/jpeg"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	newURL, _ := out["avatarUrl"].(string)
	require.NotEqual(t, url, newURL, "a different picture is a different URL")
	rr, _ = f.do(t, call{method: "GET", path: newURL, user: "bob"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "image/jpeg", rr.Header().Get("Content-Type"), "the stored type followed the bytes")
	require.Equal(t, jpegBytes(t), rr.Body.String())
	keys := []string{}
	require.NoError(t, f.bl.List(ctx, "users/", func(i blob.Info) error { keys = append(keys, i.Key); return nil }))
	require.Equal(t, []string{"users/ALICE/avatar"}, keys,
		"the replacement overwrote the one object rather than adding another")

	// Removal clears both columns, takes the object with it, and is idempotent.
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/me/avatar", user: "alice"})
	require.Equal(t, 204, rr.Code)
	u, err := f.st.Users().Get(ctx, "ALICE")
	require.NoError(t, err)
	require.Nil(t, u.AvatarHash)
	require.Equal(t, "", u.AvatarType, "the type goes with the hash")
	_, err = f.bl.Head(ctx, "users/ALICE/avatar")
	require.ErrorIs(t, err, blob.ErrNotFound, "the object is removed, not orphaned")
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE/avatar", user: "bob"})
	require.Equal(t, 404, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: newURL, user: "bob"})
	require.Equal(t, 404, rr.Code, "the old address stops working too")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Nil(t, out["avatarUrl"])
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/users/ALICE", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Nil(t, out["avatarUrl"])
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/me/avatar", user: "alice"})
	require.Equal(t, 204, rr.Code, "removing a picture that is not there is still a 204")

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/me/avatar", user: "nobody"})
	require.Equal(t, 401, rr.Code)
}

// TestAvatarTypeIsSniffed is the rule that the bytes decide and the header does not. A member who
// could declare one type and store another would choose what the avatar route later serves their
// bytes back as, and every pairing below is a mismatch in one direction or the other.
func TestAvatarTypeIsSniffed(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	png, jpg, webp := pngBytes(t), jpegBytes(t), webpBytes(t)

	// Matching pairs are stored, and the stored type is the sniffed one.
	for _, c := range []struct{ ct, body string }{{"image/png", png}, {"image/jpeg", jpg}, {"image/webp", webp}} {
		rr, _ := f.do(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: c.body, contentType: c.ct})
		require.Equal(t, 200, rr.Code, c.ct+": "+rr.Body.String())
		u, err := f.st.Users().Get(ctx, "ALICE")
		require.NoError(t, err)
		require.Equal(t, c.ct, u.AvatarType)
	}
	// A parameter on the declared type does not defeat the comparison: the media type is parsed on
	// both sides before they are compared.
	rr, _ := f.do(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: png, contentType: "image/png; charset=binary"})
	require.Equal(t, 200, rr.Code, rr.Body.String())

	// A real image under the wrong name, in both directions.
	for _, c := range []struct{ ct, body, why string }{
		{"image/jpeg", png, "declared jpeg, sniffed png"},
		{"image/png", jpg, "declared png, sniffed jpeg"},
		{"image/webp", png, "declared webp, sniffed png"},
		{"image/png", webp, "declared png, sniffed webp"},
	} {
		rr, out := f.do(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: c.body, contentType: c.ct})
		require.Equal(t, 400, rr.Code, c.why)
		require.Equal(t, "Image does not match its type", out["title"])
	}

	// And a body that is not an image at all, declared as one. The HTML case is the one that matters:
	// a stored document that a browser was willing to render as HTML would be script on this origin.
	for _, c := range []struct{ ct, body, why string }{
		{"image/png", "not an image, just text", "text declared png"},
		{"image/png", "<!DOCTYPE html><script>alert(1)</script>", "html declared png"},
		{"image/jpeg", "\x00\x01\x02\x03binary junk", "junk declared jpeg"},
		{"image/png", "", "an empty body is not a png"},
		{"image/png", "PNG", "a truncated signature is not a png"},
	} {
		rr, out := f.do(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: c.body, contentType: c.ct})
		require.Equal(t, 400, rr.Code, c.why)
		require.Equal(t, "Image does not match its type", out["title"], c.why)
	}

	// Nothing above the first accepted upload changed the stored picture, so a refusal never replaced
	// what was there.
	u, err := f.st.Users().Get(ctx, "ALICE")
	require.NoError(t, err)
	require.NotNil(t, u.AvatarHash)
	require.Equal(t, "image/png", u.AvatarType, "the last accepted upload is what stands")
	obj, err := f.bl.Get(ctx, AvatarKey("ALICE"), blob.GetOptions{})
	require.NoError(t, err)
	defer obj.Body.Close()
	stored, err := io.ReadAll(obj.Body)
	require.NoError(t, err)
	require.Equal(t, png, string(stored))
}

// TestAvatarMediaTypeRule is the other half of the type rule: which media types the API will read an
// avatar body of at all. SVG is the case that matters, because it is a script container, and it has
// to be refused by the CSRF gate and by the handler behind it.
func TestAvatarMediaTypeRule(t *testing.T) {
	f := newFixture(t)
	svg := `<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>`

	rr, out := f.do(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: svg, contentType: "image/svg+xml"})
	require.Equal(t, 415, rr.Code, "svg is refused by the media-type rule")
	require.Equal(t, "Unsupported media type", out["title"])
	require.Equal(t, "Use application/json, application/zip, application/x-ndjson, application/octet-stream or a PNG, JPEG or WebP image.", out["detail"],
		"the CSRF gate is what refused it, so the refusal is in front of the handler")

	// A multipart upload stays refused: it is what an HTML form can send without a preflight, which is
	// the whole reason the media-type rule exists.
	rr, out = f.do(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: "--x--", contentType: "multipart/form-data; boundary=x"})
	require.Equal(t, 415, rr.Code)
	require.Equal(t, "Use application/json, application/zip, application/x-ndjson, application/octet-stream or a PNG, JPEG or WebP image.", out["detail"])

	// A bearer token skips the CSRF gate by design, so the same bodies reach the handler. The handler
	// refuses them itself, which is what keeps the rule from resting on the middleware alone: an
	// agent with a token is exactly the caller the middleware never sees.
	bearer := map[string]string{"Authorization": "Bearer odp_test"}
	rr, out = f.doWithHeaders(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: svg, contentType: "image/svg+xml"}, bearer)
	require.Equal(t, 415, rr.Code, "the handler refuses svg on its own")
	require.Equal(t, "Upload a PNG, JPEG or WebP image.", out["detail"], "and this time it is the handler that said so")
	for _, ct := range []string{"image/gif", "multipart/form-data; boundary=x", "application/json", "text/html", ""} {
		rr, out = f.doWithHeaders(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: pngBytes(t), contentType: ct}, bearer)
		require.Equal(t, 415, rr.Code, "content type "+ct)
		require.Equal(t, "Upload a PNG, JPEG or WebP image.", out["detail"])
	}
	// The png still goes through on the same path, so the loop above is not passing because a bearer
	// request cannot reach the handler at all.
	rr, _ = f.doWithHeaders(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: pngBytes(t), contentType: "image/png"}, bearer)
	require.Equal(t, 200, rr.Code, rr.Body.String())
}

// errReader is a request body that must not be read: reading it is the failure the test is looking
// for, so it reports one rather than returning bytes.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("the body was read") }

// TestAvatarSizeCap pins the cap at its exact boundary, on both gates, and proves that a refused
// upload leaves nothing behind in the bucket.
func TestAvatarSizeCap(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	img := pngBytes(t)

	// The cap is set to the image's own length, so the boundary is one byte wide and can be tested
	// without a two megabyte request. Appending a byte to a PNG leaves it sniffing as a PNG, because
	// the signature is at the front: the only thing wrong with the larger body is its size.
	d := f.deps
	d.MaxAvatarBytes = int64(len(img))
	h := New(d)
	require.Equal(t, "image/png", http.DetectContentType([]byte(img+"x")), "the premise: the larger body is still a png")

	rr := serve(t, h, "PUT", "/api/v1/me/avatar", "alice", "image/png", bytes.NewReader([]byte(img)))
	require.Equal(t, 200, rr.Code, "exactly at the cap is accepted: "+rr.Body.String())

	// A declared length above the cap is refused before the body is read.
	rr = serve(t, h, "PUT", "/api/v1/me/avatar", "alice", "image/png", bytes.NewReader([]byte(img+"x")))
	require.Equal(t, 413, rr.Code, "one byte over is refused")

	// And a request that declares no length is refused by the reader instead. io.MultiReader is not
	// one of the types httptest.NewRequest can measure, so ContentLength is -1 here and the first gate
	// cannot fire: this is the streaming case, where a client that lies about its length or sends a
	// chunked body would otherwise be unbounded.
	unmeasured := io.MultiReader(bytes.NewReader([]byte(img + "x")))
	req := httptest.NewRequest("PUT", origin+"/api/v1/me/avatar", unmeasured)
	require.Equal(t, int64(-1), req.ContentLength, "the premise: this request declares no length")
	rr = serve(t, h, "PUT", "/api/v1/me/avatar", "alice", "image/png", io.MultiReader(bytes.NewReader([]byte(img+"x"))))
	require.Equal(t, 413, rr.Code, "an undeclared length is still bounded")

	// The declared length is refused before the body is read at all, which is the whole point of
	// having a gate in front of the reader: a client that announces an upload over the cap is turned
	// away rather than streamed. This body errors on its first read, so a handler that read before
	// checking would answer 500 rather than 413.
	unread := httptest.NewRequest("PUT", origin+"/api/v1/me/avatar", errReader{})
	unread.ContentLength = d.MaxAvatarBytes + 1
	unread.Header.Set("X-Test-User", "alice")
	unread.Header.Set("Origin", origin)
	unread.Header.Set("Content-Type", "image/png")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, unread)
	require.Equal(t, 413, rr.Code, "an over-cap Content-Length is refused without reading the body")

	// Nothing partial reached the bucket. BOB has uploaded nothing, so the key should not exist at
	// all: a handler that wrote the object before checking the size would have left one here.
	for _, user := range []string{"bob"} {
		rr = serve(t, h, "PUT", "/api/v1/me/avatar", user, "image/png", bytes.NewReader([]byte(img+"x")))
		require.Equal(t, 413, rr.Code)
		rr = serve(t, h, "PUT", "/api/v1/me/avatar", user, "image/png", io.MultiReader(bytes.NewReader([]byte(img+"x"))))
		require.Equal(t, 413, rr.Code)
	}
	_, err := f.bl.Head(ctx, AvatarKey("BOB"))
	require.ErrorIs(t, err, blob.ErrNotFound, "a refused upload writes no object")
	u, err := f.st.Users().Get(ctx, "BOB")
	require.NoError(t, err)
	require.Nil(t, u.AvatarHash, "and no row")

	// The fixture's own handler carries the configured cap, which the instance document reports, so
	// the number a client is told is the number that is enforced.
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/instance", user: "alice"})
	require.Equal(t, 200, rr.Code)
	profiles, _ := out["profiles"].(map[string]any)
	require.Equal(t, float64(f.deps.MaxAvatarBytes), profiles["maxAvatarBytes"])
	require.Equal(t, float64(f.deps.MaxBioBytes), profiles["maxBioBytes"])
}

// failingBlob is an object store whose Get is broken, for the one case a test cannot otherwise
// reach: the store answering an error rather than a missing object.
type failingBlob struct {
	blob.Store
	err error
}

func (f failingBlob) Get(context.Context, string, blob.GetOptions) (*blob.Object, error) {
	return nil, f.err
}

// TestAvatarErrorsAreNotCached is the rule that only an answer about the picture carries the
// picture's caching headers. The URL is versioned by the hash and the cache is a year long, so a
// failure that inherited those headers would be cached against an address that does not change until
// the member changes their picture: one hiccup in the object store and their picture is broken for a
// year, with no recovery short of clearing the cache.
func TestAvatarErrorsAreNotCached(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	rr, out := f.do(t, call{method: "PUT", path: "/api/v1/me/avatar", user: "alice", body: pngBytes(t), contentType: "image/png"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	url, _ := out["avatarUrl"].(string)

	// The two answers that are about the picture keep what they had before: the success carries both
	// headers, and so does the not-modified one, which is the answer a cached copy is revalidated
	// with. Asserting them here is what stops this test from being satisfiable by a handler that
	// simply stopped caching.
	rr, _ = f.do(t, call{method: "GET", path: url, user: "bob"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "private, max-age=31536000", rr.Header().Get("Cache-Control"))
	etag := rr.Header().Get("ETag")
	require.NotEmpty(t, etag)
	rr, _ = f.doWithHeaders(t, call{method: "GET", path: url, user: "bob"}, map[string]string{"If-None-Match": etag})
	require.Equal(t, 304, rr.Code)
	require.Equal(t, "private, max-age=31536000", rr.Header().Get("Cache-Control"))
	require.Equal(t, etag, rr.Header().Get("ETag"))

	// The object has gone while the row still names it, which is what a purge or a half-applied
	// removal leaves behind. The 404 must be as uncacheable as every other failure on the API.
	require.NoError(t, f.bl.Delete(ctx, []string{"users/ALICE/avatar"}))
	rr, _ = f.do(t, call{method: "GET", path: url, user: "bob"})
	require.Equal(t, 404, rr.Code)
	requireNotCacheable(t, rr)

	// And the store answering an error rather than a missing object, which is the hiccup the rule is
	// really about: it is transient, so caching it for a year would outlive the fault by a year.
	d := f.deps
	d.Blob = failingBlob{Store: f.bl, err: errors.New("object store is unwell")}
	h := New(d)
	rr = serve(t, h, "GET", url, "bob", "", nil)
	require.Equal(t, 500, rr.Code)
	requireNotCacheable(t, rr)
}

// requireNotCacheable asserts that an error response carries no validator and nothing a cache would
// keep: the default private, no-store from SecurityHeaders is what should still stand.
func requireNotCacheable(t *testing.T, rr *httptest.ResponseRecorder) {
	t.Helper()
	require.Empty(t, rr.Header().Get("ETag"), "an error is not a version of anything")
	cc := rr.Header().Get("Cache-Control")
	require.NotContains(t, cc, "max-age", "an error must not be stored against the versioned URL")
	require.Equal(t, "private, no-store", cc, "the default from SecurityHeaders still stands")
}
