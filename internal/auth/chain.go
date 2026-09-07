package auth

import "net/http"

// BearerFirst routes a request carrying an Authorization: Bearer header to Bearer alone, and every
// other request to Fallback. A bad bearer token is a failure in its own right: it never falls through
// to a cookie the same browser might also be sending.
type BearerFirst struct {
	Bearer   Authenticator
	Fallback Authenticator
}

func (b BearerFirst) Authenticate(r *http.Request) (*Principal, error) {
	if HasBearer(r) {
		return b.Bearer.Authenticate(r)
	}
	return b.Fallback.Authenticate(r)
}
