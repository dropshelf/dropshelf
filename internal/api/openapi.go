package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/dropshelf/dropshelf/internal/auth"
	"gopkg.in/yaml.v3"
)

// apiVersion is the version of the HTTP API, not of the binary. It changes when the surface does.
const apiVersion = "v0"

type object = map[string]any

func ref(name string) object { return object{"$ref": "#/components/schemas/" + name} }

func arrayOf(items object) object { return object{"type": "array", "items": items} }

// str describes a string field. An empty description is left out rather than emitted as an empty
// one: the document is read by people as well as by generators.
func str(desc string) object { return described(object{"type": "string"}, desc) }

func timestamp(desc string) object {
	return described(object{"type": "string", "format": "date-time"}, desc)
}

func described(o object, desc string) object {
	if desc != "" {
		o["description"] = desc
	}
	return o
}

func nullable(o object) object {
	c := object{}
	for k, v := range o {
		c[k] = v
	}
	c["type"] = []string{o["type"].(string), "null"}
	return c
}

func schema(required []string, props object) object {
	o := object{"type": "object", "properties": props}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}

func pathParam(name, desc string) object {
	return object{"name": name, "in": "path", "required": true, "schema": object{"type": "string"}, "description": desc}
}

func queryParam(name, desc string, s object) object {
	return object{"name": name, "in": "query", "required": false, "schema": s, "description": desc}
}

func jsonBody(desc string, s object) object {
	return object{"required": true, "description": desc, "content": object{"application/json": object{"schema": s}}}
}

// zipBody is the upload body of createSite and redeploySite. The archive's own top level is the site
// root, which is why index.html belongs there rather than inside a folder. A missing index.html is
// only a warning on the deploy; what earns a 422 is an archive the structural checks refuse.
func zipBody() object {
	return object{"required": true, "description": "The site as a zip archive. Its top level is the site root, so index.html belongs there and not inside a folder.",
		"content": object{"application/zip": object{"schema": object{"type": "string", "format": "binary"}}}}
}

// avatarImageTypes is the media types the avatar upload takes, in the document and in the same order
// the handler's own map is written in. Raster only: SVG is a script container.
var avatarImageTypes = []string{"image/png", "image/jpeg", "image/webp"}

// imageBody is the avatar upload body: the image itself, under one of the three media types.
func imageBody() object {
	content := object{}
	for _, ct := range avatarImageTypes {
		content[ct] = object{"schema": object{"type": "string", "format": "binary"}}
	}
	return object{"required": true, "description": "The image bytes. The declared type must match what the bytes actually are.", "content": content}
}

// imageResponse is an image answer. response() emits JSON or nothing, and neither describes a route
// that hands back the bytes of a picture.
func imageResponse(desc string) object {
	content := object{}
	for _, ct := range avatarImageTypes {
		content[ct] = object{"schema": object{"type": "string", "format": "binary"}}
	}
	return object{"description": desc, "content": content}
}

func response(desc string, s object) object {
	r := object{"description": desc}
	if s != nil {
		r["content"] = object{"application/json": object{"schema": s}}
	}
	return r
}

func problem(desc string) object {
	return object{"description": desc, "content": object{"application/problem+json": object{"schema": ref("Problem")}}}
}

type operation struct {
	summary     string
	description string
	params      []object
	requestBody object
	responses   object
	// security narrows the document's default when an operation takes fewer credentials than the API
	// as a whole. Nil means both schemes, which is what most operations accept.
	security []object
}

// sessionOnly is the security of the token endpoints that refuse a bearer token.
var sessionOnly = []object{{"session": []string{}}}

// operations is the prose half of the document, keyed by operationId. The routes table supplies the
// method and path, so a handler that is mounted but not described, or described but not mounted, is
// an error from OpenAPI rather than a silent gap.
func operations() map[string]operation {
	unauthorized := problem("No session cookie or bearer token, or the credential is expired or revoked.")
	// Every route sits behind auth.Require, which answers 503 rather than 401 when the store backing
	// the credential does not answer. It is listed on every operation for the reason the agent guide
	// gives: a client told only about the 401 would discard or regenerate a credential that was never
	// the problem.
	authUnavailable := problem("The credential could not be checked, so it has not been rejected: retry in a moment rather than replacing it.")
	// The upload operations answer 503 for a cause of their own as well, and a status can be described
	// only once, so this names both. Only the deploy cause carries a Retry-After.
	deployUnavailable := problem("This replica has too many deploys in flight, or is shutting down, or the credential could not be checked. " +
		"Retry after Retry-After seconds when the response carries one, otherwise in a moment.")
	forbiddenOwner := problem("The caller is neither the site's owner nor an admin, or the request failed the CSRF check.")
	notFound := problem("Unknown slug or id.")
	// The one query parameter both uploads take beyond their own, described once so the two cannot
	// drift apart.
	draftParam := queryParam("publish", "Optional. false uploads a draft: the deploy finishes as ready and nothing changes for visitors until it is published.",
		object{"type": "boolean"})
	return map[string]operation{
		"getMe": {summary: "Current user",
			responses: object{"200": response("The caller.", ref("User")), "401": unauthorized, "503": authUnavailable}},
		"getInstance": {summary: "Instance settings the dashboard needs",
			description: "Auth mode, retention rules, upload limits and token lifetimes. Public consequences of the configuration, no secrets.",
			responses:   object{"200": response("The instance.", ref("Instance")), "401": unauthorized, "503": authUnavailable}},
		"checkSlug": {summary: "Is this slug available?",
			description: "200 either way: an unavailable name is an answer, not an error. A taken name comes back with up to three free alternatives in suggestions.",
			params:      []object{pathParam("slug", "The name to check.")},
			responses:   object{"200": response("Availability.", ref("SlugAvailability")), "401": unauthorized, "503": authUnavailable}},
		"listSites": {summary: "List sites",
			description: "Sites the caller owns, newest update first. Admins may pass all=true for every site.",
			params: []object{
				queryParam("all", "Admins only: list every site.", object{"type": "boolean"}),
				queryParam("q", "Case-insensitive substring of the slug.", object{"type": "string"}),
				queryParam("limit", "Page size, 1 to 200. Default 50.", object{"type": "integer", "minimum": 1, "maximum": 200}),
				queryParam("cursor", "The nextCursor of the previous page.", object{"type": "string"}),
			},
			responses: object{"200": response("One page.", ref("SitePage")), "400": problem("Bad limit or a cursor this API did not issue."),
				"401": unauthorized, "403": problem("all=true without admin."), "503": authUnavailable}},
		"createSite": {summary: "Create a site from a zip",
			description: "Answers 202 as soon as the rows exist; the upload runs in the background. Poll getDeploy with wait= for the outcome. deploy.source is web for a session and api for a bearer token.",
			params: []object{
				queryParam("slug", "Optional. 1 to 53 lowercase letters, digits and hyphens, not starting or ending with a hyphen and without --. Generated when omitted.", object{"type": "string"}),
				queryParam("retention", "Optional. 1d to the instance maximum (365d by default), or pinned when the instance allows it. Defaults to the instance default.", object{"type": "string"}),
				queryParam("visibility", "Optional. public (default), private or restricted.", object{"type": "string"}),
				draftParam,
			},
			requestBody: zipBody(),
			responses: object{"202": response("Accepted.", ref("DeployAccepted")), "400": problem("Invalid slug, retention or visibility."), "401": unauthorized,
				"403": problem("Per-user site limit reached, or CSRF."), "409": problem("Slug taken or reserved."), "413": problem("Zip larger than deploy.maxZipBytes."),
				"415": problem("Content-Type is not application/zip."), "422": problem("The zip was rejected by the structural checks; detail names the entry."),
				"503": deployUnavailable}},
		"getSite": {summary: "Site metadata",
			description: "Any member may read a public site. A private or restricted site the caller may not see is a 404, the same as an unknown name.",
			params:      []object{pathParam("slug", "The site.")},
			responses:   object{"200": response("The site.", ref("Site")), "401": unauthorized, "404": notFound, "503": authUnavailable}},
		"updateSite": {summary: "Change retention, name or visibility",
			description: "Any subset of the three. Each is written by its own field-scoped statement, so the request is safe to send while a deploy of the same site is running. A rename frees the old name at once and both names appear in the answer's url. 404 is also the answer for a site the caller may not see.",
			params:      []object{pathParam("slug", "The site.")},
			requestBody: jsonBody("The fields to change.", ref("SitePatch")),
			responses: object{"200": response("The updated site.", ref("Site")), "400": problem("Invalid retention, slug or visibility."), "401": unauthorized,
				"403": forbiddenOwner, "404": notFound, "409": problem("The new slug is taken or reserved."), "503": authUnavailable}},
		"deleteSite": {summary: "Delete a site",
			description: "Soft delete: the site stops serving at once and its objects are purged later. Refused while a deploy is pending.",
			params:      []object{pathParam("slug", "The site.")},
			responses: object{"204": response("Deleted.", nil), "401": unauthorized, "403": forbiddenOwner, "404": notFound,
				"409": problem("A deploy is in progress."), "503": authUnavailable}},
		"redeploySite": {summary: "Redeploy a site from a zip",
			description: "Same contract as createSite. The current version keeps serving until the new one is live.",
			params:      []object{pathParam("slug", "The site."), draftParam},
			requestBody: zipBody(),
			responses: object{"202": response("Accepted.", ref("DeployAccepted")), "401": unauthorized, "403": forbiddenOwner, "404": notFound,
				"409": problem("A deploy is already in progress."), "413": problem("Zip too large."), "415": problem("Content-Type is not application/zip."),
				"422": problem("Zip rejected."), "503": deployUnavailable}},
		"listVersions": {summary: "Every version of a site",
			description: "Newest first, every status. Anyone who may see the site may list them. live marks the one serving; ready is a draft; superseded was live once; a purged version is history only.",
			params:      []object{pathParam("slug", "The site.")},
			responses:   object{"200": response("Every deploy, newest first. Complete, not a page.", ref("VersionPage")), "401": unauthorized, "404": notFound, "503": authUnavailable}},
		"publishVersion": {summary: "Make a version the live one",
			description: "Owner or admin. The version must be ready or superseded with its objects still present. The live version becomes superseded, the retention clock restarts, and the answer is the site as it now stands. Refused while a deploy is pending. " +
				"There is no body; a caller using the session cookie must still send Content-Type: application/json, because the CSRF check requires a declared media type on POST, PUT and PATCH.",
			params: []object{pathParam("slug", "The site."), pathParam("id", "The deploy id from listVersions.")},
			responses: object{"200": response("The site, now serving that version.", ref("Site")), "401": unauthorized, "403": forbiddenOwner,
				"404": problem("Unknown slug, or a deploy that is not this site's."), "409": problem("Already live, not a version (pending or failed), a deploy in progress, or the site changed while publishing."),
				"410": problem("The version's objects have been purged."), "415": problem("Sent from a session without Content-Type: application/json."),
				"503": authUnavailable}},
		// The four reaction routes carry no body. A caller on the session cookie still declares
		// Content-Type: application/json on the two PUTs, for the reason publishVersion does: the CSRF
		// check requires a declared media type on POST, PUT and PATCH whether or not anything is sent.
		// A client that does send {} is accepted too; the body is not read either way.
		"likeSite": {summary: "Like a site",
			description: "Idempotent: liking twice leaves one like. Visible to everyone who can see the site. 404 for a site the caller may not see, the same as an unknown name. " +
				"There is no body; a caller using the session cookie must still send Content-Type: application/json.",
			params: []object{pathParam("slug", "The site.")},
			responses: object{"204": response("Liked.", nil), "401": unauthorized, "404": notFound,
				"415": problem("Sent from a session without Content-Type: application/json."), "503": authUnavailable}},
		"unlikeSite": {summary: "Remove a like",
			description: "Idempotent: removing a like that is not there is still a 204.",
			params:      []object{pathParam("slug", "The site.")},
			responses:   object{"204": response("Not liked.", nil), "401": unauthorized, "404": notFound, "503": authUnavailable}},
		"bookmarkSite": {summary: "Bookmark a site",
			description: "Idempotent, and private to the caller: nobody else's answer mentions it, not the site's owner's and not an admin's. " +
				"There is no body; a caller using the session cookie must still send Content-Type: application/json.",
			params: []object{pathParam("slug", "The site.")},
			responses: object{"204": response("Bookmarked.", nil), "401": unauthorized, "404": notFound,
				"415": problem("Sent from a session without Content-Type: application/json."), "503": authUnavailable}},
		"unbookmarkSite": {summary: "Remove a bookmark",
			description: "Idempotent: removing a bookmark that is not there is still a 204.",
			params:      []object{pathParam("slug", "The site.")},
			responses:   object{"204": response("Not bookmarked.", nil), "401": unauthorized, "404": notFound, "503": authUnavailable}},
		"listComments": {summary: "Comments on a site",
			description: "Oldest first, paged. Anyone who may see the site may read them.",
			params: []object{pathParam("slug", "The site."), queryParam("limit", "Page size, 1 to 200. Default 50.", object{"type": "integer", "minimum": 1, "maximum": 200}),
				queryParam("cursor", "The nextCursor of the previous page.", object{"type": "string"})},
			responses: object{"200": response("One page.", ref("CommentPage")), "400": problem("Bad limit, or a cursor this API did not issue."),
				"401": unauthorized, "404": notFound, "503": authUnavailable}},
		"addComment": {summary: "Comment on a site",
			description:
			// The cap is in bytes because it is a storage bound: a comment of multi-byte characters
			// reaches it sooner than one of the same number of ASCII characters.
			"Text only; nothing interprets it. Visible to everyone who can see the site. The body is trimmed of surrounding space and is at most social.maxCommentBytes bytes, which GET /api/v1/instance reports. " +
				"Control characters are refused, a newline, a carriage return and a tab excepted.",
			params:      []object{pathParam("slug", "The site.")},
			requestBody: jsonBody("The text.", ref("CommentCreate")),
			responses: object{"201": response("The comment.", ref("Comment")),
				"400": problem("Empty after trimming, over the byte cap, or carrying a control character."),
				"401": unauthorized, "404": notFound,
				"415": problem("Sent from a session without Content-Type: application/json."), "503": authUnavailable}},
		"deleteComment": {summary: "Delete a comment",
			description: "The comment's author, the site's owner or an admin. The row is removed. A comment that is not this site's is a 404.",
			params:      []object{pathParam("slug", "The site."), pathParam("id", "The comment id.")},
			responses: object{"204": response("Deleted.", nil), "401": unauthorized, "403": problem("Not the author, the site's owner or an admin."),
				"404": problem("Unknown slug, or a comment that is not this site's."), "503": authUnavailable}},
		"myBookmarks": {summary: "My bookmarked sites",
			description: "The caller's own bookmarks, newest first, and only sites the caller may still see: a bookmark on a site since made private drops out rather than naming it.",
			params: []object{queryParam("limit", "Page size, 1 to 200. Default 50.", object{"type": "integer", "minimum": 1, "maximum": 200}),
				queryParam("cursor", "The nextCursor of the previous page.", object{"type": "string"})},
			responses: object{"200": response("One page.", ref("SitePage")), "400": problem("Bad limit, or a cursor this API did not issue."),
				"401": unauthorized, "503": authUnavailable}},
		"getUser": {summary: "A member's profile", description: "Any member. siteCount counts the sites the caller may see, so it agrees with the list at /sites under it.",
			params:    []object{pathParam("id", "The user id, as it appears in a site's owner.")},
			responses: object{"200": response("The profile.", ref("Profile")), "401": unauthorized, "404": notFound, "503": authUnavailable}},
		"listUserSites": {summary: "A member's sites",
			description: "Newest update first, filtered to what the caller may see: public sites, the caller's own, and restricted sites shared with them.",
			params: []object{pathParam("id", "The user id."), queryParam("q", "Case-insensitive substring of the slug.", object{"type": "string"}),
				queryParam("limit", "Page size, 1 to 200. Default 50.", object{"type": "integer", "minimum": 1, "maximum": 200}),
				queryParam("cursor", "The nextCursor of the previous page.", object{"type": "string"})},
			responses: object{"200": response("One page.", ref("SitePage")), "400": problem("Bad limit, or a cursor this API did not issue."),
				"401": unauthorized, "404": notFound, "503": authUnavailable}},
		"updateMe": {summary: "Change my bio",
			description: "Text, trimmed, at most profiles.maxBioBytes bytes, which GET /api/v1/instance reports. The cap counts the bytes of the text itself, not of the JSON that carries it. Control characters are refused, a newline, a carriage return and a tab excepted.",
			requestBody: jsonBody("The bio.", ref("MePatch")),
			responses: object{"200": response("The caller.", ref("User")), "400": problem("Missing bio, over the byte cap, or carrying a control character."),
				"401": unauthorized, "415": problem("Sent from a session without Content-Type: application/json."), "503": authUnavailable}},
		"putAvatar": {summary: "Upload my picture",
			description: "The body is the image: PNG, JPEG or WebP, declared in Content-Type and checked against the bytes, at most profiles.maxAvatarBytes. The bytes decide: an image whose content does not match its declared type is refused rather than stored under either name. Replaces the previous one.",
			requestBody: imageBody(),
			responses: object{"200": response("The caller, avatarUrl set.", ref("User")), "400": problem("The bytes are not the declared type."),
				"401": unauthorized, "413": problem("Larger than profiles.maxAvatarBytes."),
				"415": problem("Not PNG, JPEG or WebP. SVG is refused: it is a script container."), "503": authUnavailable}},
		"deleteAvatar": {summary: "Remove my picture",
			description: "Idempotent: removing a picture that is not there is still a 204. avatarUrl becomes null and picture, when the identity provider sent one, stands in again.",
			responses:   object{"204": response("Removed.", nil), "401": unauthorized, "503": authUnavailable}},
		"getAvatar": {summary: "A member's uploaded picture",
			description: "Served with the stored type, nosniff, Content-Disposition: inline and a year-long private cache; the URL's v= is the hash, so a new picture is a new URL and nothing has to expire. Authenticated like every other route here.",
			params:      []object{pathParam("id", "The user id.")},
			responses: object{"200": imageResponse("The image."), "304": response("Not modified; the ETag matched.", nil), "401": unauthorized,
				"404": problem("Unknown user, or no picture uploaded."), "503": authUnavailable}},
		"listViewers": {summary: "Who may see a restricted site",
			description: "Owner or admin. Each entry names the address invited and, once that person has logged in, their account.",
			params:      []object{pathParam("slug", "The site.")},
			responses: object{"200": response("Every viewer, oldest first. Complete, not a page.", ref("GrantPage")), "401": unauthorized,
				"403": forbiddenOwner, "404": notFound, "503": authUnavailable}},
		"addViewer": {summary: "Invite an address to see a restricted site",
			description: "Owner or admin. The address need not have an account yet; the grant opens at that person's first login. Grants only matter while visibility is restricted.",
			params:      []object{pathParam("slug", "The site.")},
			requestBody: jsonBody("The address.", ref("GrantCreate")),
			responses: object{"201": response("The grant.", ref("Grant")), "400": problem("Not an email address."), "401": unauthorized,
				"403": forbiddenOwner, "404": notFound, "409": problem("Already invited."), "503": authUnavailable}},
		"removeViewer": {summary: "Withdraw an invitation",
			description: "Owner or admin. Takes effect on the next request everywhere.",
			params:      []object{pathParam("slug", "The site."), pathParam("email", "The address, URL-encoded.")},
			responses:   object{"204": response("Removed.", nil), "401": unauthorized, "403": forbiddenOwner, "404": notFound, "503": authUnavailable}},
		"getDeploy": {summary: "Deploy status",
			description: "With wait=, long-polls until the deploy is terminal or the wait elapses (capped at the instance's longPollMax), then answers 200 with whatever the status is. Includes site when the deploy is live. A deploy of a site the caller may not see is a 404, the same as an unknown id.",
			params: []object{pathParam("id", "The deploy id from createSite or redeploySite."),
				queryParam("wait", "How long to wait for a terminal status, e.g. 30s.", object{"type": "string"})},
			responses: object{"200": response("The deploy.", ref("Deploy")), "400": problem("Bad wait value."), "401": unauthorized,
				"404": notFound, "503": authUnavailable}},
		"listTokens": {summary: "My personal access tokens",
			description: "Never returns plaintext. The list is complete and is not paged: every token of the caller is in items, and there is no cursor to follow.",
			responses:   object{"200": response("Every token of the caller, newest first. Complete, not a page.", ref("TokenPage")), "401": unauthorized, "503": authUnavailable}},
		"createToken": {summary: "Create a personal access token",
			description: "Returns the plaintext once. expiresIn defaults to the instance's tokens.defaultTTL and is silently capped at tokens.maxTTL; read expiresAt in the response. Requires a session: a bearer token cannot mint tokens.",
			requestBody: jsonBody("Name and lifetime.", ref("TokenCreate")),
			security:    sessionOnly,
			responses: object{"201": response("The new token, plaintext included.", ref("NewToken")), "400": problem("Missing name or bad expiresIn."),
				"401": unauthorized, "403": problem("Called with a bearer token, or CSRF."), "503": authUnavailable}},
		"deleteToken": {summary: "Revoke a token",
			description: "Requires a session. A token that belongs to someone else is a 404.",
			params:      []object{pathParam("id", "The token id.")},
			security:    sessionOnly,
			responses: object{"204": response("Revoked.", nil), "401": unauthorized, "403": problem("Called with a bearer token, or CSRF."),
				"404": notFound, "503": authUnavailable}},
		"updateUser": {summary: "Disable or re-enable a user",
			description: "Admin only. On the control plane a disabled user's sessions stop at once on the replica that handled this call and within 30 seconds on the others, which is how long each caches a user row; on site hosts they stop within half the session TTL. Their tokens stop at once everywhere, because a bearer token reads the user row on every request.",
			params:      []object{pathParam("id", "The user id, as it appears in a site's owner.")},
			requestBody: jsonBody("The new state.", ref("UserPatch")),
			responses: object{"200": response("The user.", ref("AdminUser")), "400": problem("disabled missing, or an admin disabling themselves."),
				"401": unauthorized, "403": problem("Not an admin, or the request failed the CSRF check."), "404": notFound,
				"503": authUnavailable}},
	}
}

// sessionCookieName is the name of the session cookie an instance served at serverURL sets. The codec
// drops the __Host- prefix over plain http because browsers refuse prefixed cookies there
// (auth.CookieName), so a client generated against a development or Compose instance has to send the
// unprefixed name. The scheme test mirrors config.Config.IsDev: everything but plain http is secure.
func sessionCookieName(serverURL string) string {
	u, err := url.Parse(serverURL)
	return auth.CookieName(auth.CookieSession, err != nil || u.Scheme != "http")
}

func components(sessionCookie string) object {
	deploy := schema([]string{"id", "status", "fileCount", "totalBytes", "source", "version", "createdAt"}, object{
		"id":         str("ULID."),
		"status":     object{"type": "string", "enum": []string{"pending", "live", "ready", "superseded", "failed"}},
		"version":    object{"type": "integer", "description": "This deploy's number within its site, counting from 1. It is what a preview address names; id stays the handle every other route takes."},
		"fileCount":  object{"type": "integer"},
		"totalBytes": object{"type": "integer", "format": "int64"},
		"source":     object{"type": "string", "enum": []string{"web", "api"}, "description": "web for a session, api for a bearer token."},
		"error":      str("Why the deploy failed. Present only when status is failed."),
		"createdAt":  timestamp("When the deploy was accepted."),
		"finishedAt": nullable(timestamp("When it became live or failed.")),
		"site":       object{"$ref": "#/components/schemas/Site", "description": "Present when the deploy is live, ready or superseded."},
	})
	return object{
		"securitySchemes": object{
			"bearer": object{"type": "http", "scheme": "bearer", "description": "A personal access token, odp_ followed by 43 characters. Create one in the dashboard."},
			"session": object{"type": "apiKey", "in": "cookie", "name": sessionCookie,
				"description": "The dashboard session cookie. Its name has no __Host- prefix on an instance served over plain http, " +
					"because browsers refuse prefixed cookies there. Unsafe methods must also send an Origin header equal to the " +
					"control plane's origin; a request that sends no Origin at all passes instead on Sec-Fetch-Site: same-origin. " +
					"POST, PUT and PATCH must declare Content-Type: application/json or application/zip on top of that, whether or not " +
					"they carry a body; DELETE is held to the Origin rule alone."},
		},
		"schemas": object{
			"Problem": schema([]string{"type", "title", "status"}, object{
				"type": str("Always about:blank in v0."), "title": str("Short human summary."), "status": object{"type": "integer"},
				"detail": str("What to change. Safe to show a user."), "instance": str("The request path."),
			}),
			"User": schema([]string{"id", "email", "name", "admin", "bio", "avatarUrl"}, object{
				"id": str("ULID."), "email": str(""), "name": str(""), "picture": str("URL from the identity provider, when it sent one."), "admin": object{"type": "boolean"},
				"bio":       str("The member's own text. Empty when they have not written one."),
				"avatarUrl": nullable(str("Where the uploaded picture is served, with its hash as the cache key. null when none is uploaded; picture is the fallback.")),
			}),
			"Profile": schema([]string{"id", "email", "name", "avatarUrl", "bio", "siteCount", "createdAt"}, object{
				"id": str("ULID."), "email": str(""), "name": str(""), "picture": str("URL from the identity provider, when it sent one."),
				"avatarUrl": nullable(str("Where the uploaded picture is served, with its hash as the cache key. null when none is uploaded; picture is the fallback.")),
				"bio":       str("The member's own text. Empty when they have not written one."),
				"siteCount": object{"type": "integer", "description": "How many of that member's sites the caller may see, which is what listUserSites returns."},
				"createdAt": timestamp("When the member first logged in."),
			}),
			"MePatch": schema([]string{"bio"}, object{
				"bio": str("Text, trimmed, at most profiles.maxBioBytes bytes. The cap counts the bytes of the text itself, not of the JSON that carries it, so escaping non-ASCII does not bring a body closer to it."),
			}),
			"Owner":  schema([]string{"id", "email", "name"}, object{"id": str("ULID."), "email": str(""), "name": str("")}),
			"Deploy": deploy,
			"Version": object{"allOf": []object{ref("Deploy"), schema([]string{"createdBy", "purged", "live"}, object{
				"createdBy":  ref("Owner"),
				"purged":     object{"type": "boolean", "description": "The objects are gone; the row stays as history and the version cannot be previewed or published."},
				"live":       object{"type": "boolean"},
				"previewUrl": str("This version's own address, v<version>--<slug> under the base domain. A manager who opens it is served this version there; the site's own address always serves the live one. Absent when purged, pending or failed, or when the address would not fit in a DNS label."),
			})}},
			"VersionPage": schema([]string{"items"}, object{"items": arrayOf(ref("Version"))}),
			"Social": schema([]string{"likes", "comments", "likedByMe", "bookmarkedByMe"}, object{
				"likes":          object{"type": "integer", "description": "Everyone's likes on this site."},
				"comments":       object{"type": "integer", "description": "Everyone's comments on this site."},
				"likedByMe":      object{"type": "boolean"},
				"bookmarkedByMe": object{"type": "boolean", "description": "The caller's own bookmark. Nobody else's answer reports it."},
			}),
			"Comment": schema([]string{"id", "author", "body", "createdAt"}, object{
				"id": str("ULID."), "author": ref("Owner"), "body": str("Plain text."), "createdAt": timestamp(""),
			}),
			"CommentPage": schema([]string{"items"}, object{"items": arrayOf(ref("Comment")),
				"nextCursor": str("Pass as cursor= for the next page. Absent on the last page.")}),
			"CommentCreate": schema([]string{"body"}, object{
				"body": str("Text, trimmed, at most social.maxCommentBytes bytes. The cap counts the bytes of the text itself, not of the JSON that carries it, so escaping non-ASCII does not bring a body closer to it."),
			}),
			"Site": schema([]string{"slug", "url", "owner", "visibility", "social", "retention", "expiresAt", "currentDeploy", "createdAt", "updatedAt"}, object{
				"slug":          str("The subdomain label."),
				"url":           str("Where the site is served."),
				"owner":         ref("Owner"),
				"visibility":    object{"type": "string", "enum": []string{"public", "private", "restricted"}},
				"social":        ref("Social"),
				"retention":     str("Always whole days as Nd, or pinned. Retention is stored and computed in whole days, so no finer value can appear here."),
				"expiresAt":     nullable(timestamp("null when pinned.")),
				"currentDeploy": object{"oneOf": []object{ref("Deploy"), {"type": "null"}}, "description": "null until the first deploy is live."},
				"createdAt":     timestamp(""),
				"updatedAt":     timestamp(""),
			}),
			"SitePage": schema([]string{"items"}, object{"items": arrayOf(ref("Site")), "nextCursor": str("Pass as cursor= for the next page. Absent on the last page.")}),
			"SlugAvailability": schema([]string{"available"}, object{
				"available":   object{"type": "boolean"},
				"reason":      object{"type": "string", "enum": []string{"taken", "reserved", "invalid"}, "description": "Present when available is false."},
				"suggestions": arrayOf(str("Free alternatives, the name with a number on the end. Present when reason is taken; may be empty.")),
			}),
			"DeployAccepted": schema([]string{"deploy", "site"}, object{"deploy": ref("Deploy"), "site": ref("Site")}),
			"SitePatch": schema(nil, object{
				"retention":  str("Whole days as Nd, from 1d to the instance maximum, or pinned."),
				"slug":       str("A new name, under the same rules as the slug query parameter of createSite. The old name is free as soon as the answer comes back."),
				"visibility": str("public, private or restricted."),
			}),
			"Grant": schema([]string{"email", "user", "addedAt"}, object{
				"email":   str("The canonical address the invitation was stored under."),
				"user":    object{"oneOf": []object{ref("Owner"), {"type": "null"}}, "description": "null until that address has logged in."},
				"addedAt": timestamp(""),
			}),
			"GrantPage":   schema([]string{"items"}, object{"items": arrayOf(ref("Grant"))}),
			"GrantCreate": schema([]string{"email"}, object{"email": str("A bare address such as colleague@example.com.")}),
			"Token": schema([]string{"id", "name", "prefix", "createdAt", "lastUsedAt", "expiresAt"}, object{
				"id": str("ULID."), "name": str("The label given at creation."), "prefix": str("The first 8 characters after odp_, for recognising the token."),
				"createdAt": timestamp(""), "lastUsedAt": nullable(timestamp("Updated at most once a minute.")), "expiresAt": timestamp(""),
			}),
			"TokenPage": schema([]string{"items"}, object{"items": arrayOf(ref("Token"))}),
			"TokenCreate": schema([]string{"name"}, object{
				"name":      str("1 to 64 characters."),
				"expiresIn": str("A duration such as 90d or 12h. Defaults to tokens.defaultTTL, capped at tokens.maxTTL."),
			}),
			"NewToken":  object{"allOf": []object{ref("Token"), schema([]string{"token"}, object{"token": str("The plaintext. Shown once; store it now.")})}},
			"UserPatch": schema([]string{"disabled"}, object{"disabled": object{"type": "boolean"}}),
			"AdminUser": schema([]string{"id", "email", "name", "admin", "disabledAt", "createdAt", "lastLoginAt"}, object{
				"id": str("ULID."), "email": str(""), "name": str(""), "admin": object{"type": "boolean"},
				"disabledAt": nullable(timestamp("null when the user is active.")), "createdAt": timestamp(""), "lastLoginAt": timestamp(""),
			}),
			"Instance": schema([]string{"version", "authProvider", "baseDomain", "retention", "limits", "tokens", "deploy", "social", "profiles"}, object{
				"version":      str("The server build."),
				"authProvider": object{"type": "string", "enum": []string{"none", "oidc"}},
				"baseDomain":   str("Sites are served at <slug>.<baseDomain>."),
				"retention": schema([]string{"default", "presets", "maxCustom", "allowPinned"}, object{
					"default": str("Always whole days as Nd, e.g. 7d."), "presets": arrayOf(str("Whole days as Nd.")),
					"maxCustom": str("Always whole days as Nd, e.g. 365d. The ceiling for a custom retention."), "allowPinned": object{"type": "boolean"},
				}),
				"limits": schema([]string{"maxZipBytes", "maxFiles", "maxFileBytes", "maxTotalBytes", "maxSitesPerUser"}, object{
					"maxZipBytes": object{"type": "integer", "format": "int64"}, "maxFiles": object{"type": "integer"},
					"maxFileBytes": object{"type": "integer", "format": "int64"}, "maxTotalBytes": object{"type": "integer", "format": "int64"},
					"maxSitesPerUser": object{"type": "integer", "description": "0 means unlimited."},
				}),
				// Unlike retention, a token lifetime is not held to whole days: internal/config asks only
				// that both are positive and that the default is not above the ceiling. So a value that is
				// a whole number of days renders as Nd and anything finer renders in Go's duration format,
				// and a client that parses only Nd reads the wrong shape from an instance configured in
				// hours.
				"tokens": schema([]string{"defaultTTL", "maxTTL"}, object{
					"defaultTTL": str("A token lifetime: whole days as Nd (e.g. 90d), or a Go duration when it is not a whole number of days (e.g. 12h0m0s)."),
					"maxTTL":     str("A token lifetime: whole days as Nd (e.g. 365d), or a Go duration when it is not a whole number of days (e.g. 732h0m0s). A longer expiresIn is capped to this, not refused."),
				}),
				"deploy": schema([]string{"keepHistory"}, object{
					"keepHistory": object{"type": "integer", "description": "How many finished, non-live versions each site keeps besides the live one. 0 keeps none."},
				}),
				"social": schema([]string{"maxCommentBytes"}, object{
					"maxCommentBytes": object{"type": "integer", "description": "The longest comment addComment accepts, in bytes after trimming."},
				}),
				"profiles": schema([]string{"maxAvatarBytes", "maxBioBytes"}, object{
					"maxAvatarBytes": object{"type": "integer", "format": "int64", "description": "The largest avatar putAvatar accepts, in bytes."},
					"maxBioBytes":    object{"type": "integer", "description": "The longest bio updateMe accepts, in bytes after trimming."},
				}),
			}),
		},
	}
}

// OpenAPI builds the 3.1 document for an instance served at serverURL (no trailing slash).
func OpenAPI(serverURL string) (map[string]any, error) {
	return buildOpenAPI(serverURL, (&handlers{}).routes(), operations())
}

// buildOpenAPI assembles the document from a route table and an operations map, and refuses to
// describe a surface where the two disagree. It consumes ops.
func buildOpenAPI(serverURL string, routes []route, ops map[string]operation) (map[string]any, error) {
	paths := object{}
	for _, rt := range routes {
		op, ok := ops[rt.operationID]
		if !ok {
			return nil, fmt.Errorf("openapi: route %s %s has no operation %q", rt.method, rt.path, rt.operationID)
		}
		item, _ := paths[rt.path].(object)
		if item == nil {
			item = object{}
			paths[rt.path] = item
		}
		o := object{"operationId": rt.operationID, "summary": op.summary, "responses": op.responses}
		if op.description != "" {
			o["description"] = op.description
		}
		if len(op.params) > 0 {
			o["parameters"] = op.params
		}
		if op.requestBody != nil {
			o["requestBody"] = op.requestBody
		}
		if len(op.security) > 0 {
			o["security"] = op.security
		}
		item[strings.ToLower(rt.method)] = o
		delete(ops, rt.operationID)
	}
	if len(ops) > 0 {
		names := make([]string, 0, len(ops))
		for k := range ops {
			names = append(names, k)
		}
		sort.Strings(names)
		return nil, fmt.Errorf("openapi: operations without a route: %s", strings.Join(names, ", "))
	}
	return object{
		"openapi": "3.1.0",
		"info": object{
			"title":   "dropshelf API",
			"version": apiVersion,
			"description": "Deploy a static site with one request, poll until it is live, redeploy, change retention, delete. " +
				"Authenticate with a bearer token (Authorization: Bearer odp_...) or the dashboard session cookie. " +
				"Errors are RFC 9457 application/problem+json. The agent guide is at /docs/agents.md.",
			// The repository ships the Apache-2.0 text, so this is the licence of the described server as
			// well as of the document. identifier is the 3.1 SPDX form and excludes url.
			"license": object{"name": "Apache-2.0", "identifier": "Apache-2.0"},
		},
		"servers":    []object{{"url": serverURL}},
		"security":   []object{{"bearer": []string{}}, {"session": []string{}}},
		"paths":      paths,
		"components": components(sessionCookieName(serverURL)),
	}, nil
}

// OpenAPIJSON is the served form: indented, with a trailing newline.
func OpenAPIJSON(serverURL string) ([]byte, error) {
	doc, err := OpenAPI(serverURL)
	if err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// OpenAPIYAML is the checked-in form. yaml.v3 sorts map keys, so the output is stable across runs.
func OpenAPIYAML(serverURL string) ([]byte, error) {
	doc, err := OpenAPI(serverURL)
	if err != nil {
		return nil, err
	}
	return yaml.Marshal(doc)
}
