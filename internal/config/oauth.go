package config

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"
)

// LoopbackHost reports whether host names this machine the way RFC 8252 section 7.3 means: the
// address a native client listens on for its redirect. host is url.URL.Hostname's form.
func LoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// ValidOAuthRedirectURI is the one rule for a redirect URI an OAuth client may declare, whether an
// operator pins it here or a client's metadata document lists it: plain http only to this machine,
// https anywhere, and nothing a redirect could be smuggled through.
func ValidOAuthRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	switch {
	case u.User != nil || u.Fragment != "" || u.RawQuery != "":
		return errors.New("must have no userinfo, query or fragment")
	case u.Scheme == "http" && LoopbackHost(u.Hostname()):
		return nil
	case u.Scheme == "https" && u.Host != "":
		return nil
	}
	return errors.New("must be http to localhost, 127.0.0.1 or [::1], or https")
}

// ValidOAuthClientURL is the shape a client identifier, or a prefix of one, must have before it is
// ever fetched: https, a host, a path that path.Clean leaves alone, and nothing else.
func ValidOAuthClientURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("must be an https URL with no userinfo, query or fragment")
	}
	// A path Clean would change has a dot segment or a doubled slash in it, which is how a prefix
	// entry would be walked out of. An encoded one (RawPath set) is refused for the same reason.
	clean := path.Clean(u.Path)
	if u.Path == "" || u.Path == "/" || u.RawPath != "" || (u.Path != clean && u.Path != clean+"/") {
		return errors.New("must have a plain path")
	}
	return nil
}

func validateOAuth(o *OAuthConfig, maxTokenTTL time.Duration, ve *ValidationErrors) {
	if d := o.AccessTokenTTL.D(); d < 5*time.Minute || d > 24*time.Hour {
		ve.add("auth.oauth.accessTokenTTL must be between 5m and 24h, got %s", o.AccessTokenTTL)
	}
	if o.IdleTTL.D() <= 0 {
		ve.add("auth.oauth.idleTTL must be positive")
	} else if o.IdleTTL.D() > maxTokenTTL {
		ve.add("auth.oauth.idleTTL exceeds tokens.maxTTL")
	}
	if len(o.Clients) == 0 {
		ve.add("auth.oauth.clients must name at least one client when auth.oauth.enabled is true")
	}
	for i, c := range o.Clients {
		at := fmt.Sprintf("auth.oauth.clients[%d]", i)
		switch {
		case (c.ID == "") == (c.IDPrefix == ""):
			ve.add("%s must have exactly one of id and idPrefix", at)
			continue
		case c.ID != "":
			if err := ValidOAuthClientURL(c.ID); err != nil {
				ve.add("%s.id %q %v", at, c.ID, err)
			}
		default:
			if err := ValidOAuthClientURL(c.IDPrefix); err != nil {
				ve.add("%s.idPrefix %q %v", at, c.IDPrefix, err)
			} else if !strings.HasSuffix(c.IDPrefix, "/") {
				ve.add("%s.idPrefix %q must end in /", at, c.IDPrefix)
			}
		}
		if (c.Name != "") != (len(c.RedirectURIs) > 0) {
			ve.add("%s pins a client with name and redirectURIs together, or neither", at)
		}
		if c.IDPrefix != "" && c.Pinned() {
			ve.add("%s can only pin a client named by id, not by idPrefix", at)
		}
		for _, r := range c.RedirectURIs {
			if err := ValidOAuthRedirectURI(r); err != nil {
				ve.add("%s.redirectURIs: %q %v", at, r, err)
			}
		}
	}
}
