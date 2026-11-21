package connector

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Sealer seals sources' credentials at rest with connectors.secrets: the first secret seals, every
// one opens, so rotation is putting a new secret first and resealing (design section 6.3).
type Sealer struct{ codec *auth.Codec }

func NewSealer(secrets []string) (*Sealer, error) {
	c, err := auth.NewCodec(secrets, true, "")
	if err != nil {
		return nil, fmt.Errorf("connector: connectors.secrets: %w", err)
	}
	return &Sealer{codec: c}, nil
}

// Seal encrypts secret. The bytes travel as base64 inside the sealed value, so a binary credential
// opens exactly as it was sealed.
func (s *Sealer) Seal(secret []byte) ([]byte, error) {
	v, err := s.codec.Seal(auth.SealConnectorSecret, secret)
	if err != nil {
		return nil, err
	}
	return []byte(v), nil
}

// Open never says why a value did not open.
func (s *Sealer) Open(sealed []byte) ([]byte, error) {
	var v []byte
	if s == nil || s.codec.Open(auth.SealConnectorSecret, string(sealed), &v) != nil {
		return nil, errors.New("connector: the stored credential does not open with connectors.secrets")
	}
	return v, nil
}

// SealSignIn seals what a member's sign-in to a source must remember until they return from it, as
// a value fit for a cookie. It is encrypted, not only signed: it holds what the browser must not read.
func (s *Sealer) SealSignIn(v any) (string, error) { return s.codec.Seal(auth.SealConnectorSignIn, v) }

// OpenSignIn opens a SealSignIn value into v. It never says why a value did not open.
func (s *Sealer) OpenSignIn(sealed string, v any) error {
	if s == nil || s.codec.Open(auth.SealConnectorSignIn, sealed, v) != nil {
		return errors.New("connector: the sign-in does not open")
	}
	return nil
}

var (
	// ErrBadSecretRef is a reference that is not ${DROPSHELF_CONNECTOR_…}. The prefix keeps an admin
	// from pointing a source at their own database with the session secret as its password.
	ErrBadSecretRef = errors.New("connector: a credential reference is ${DROPSHELF_CONNECTOR_NAME}")
	// ErrMissingSecretRef is a reference to a variable the server's environment does not set.
	ErrMissingSecretRef = errors.New("connector: the credential's environment variable is not set")
)

var secretRef = regexp.MustCompile(`^\$\{(DROPSHELF_CONNECTOR_[A-Z0-9_]+)\}$`)

// IsSecretRef reports whether a typed credential is a reference rather than a value. Anything
// shaped like ${…} counts, so a reference with the wrong prefix is refused rather than sealed.
func IsSecretRef(s string) bool {
	return len(s) > 3 && s[0] == '$' && s[1] == '{' && s[len(s)-1] == '}'
}

// CheckSecretRef is ErrBadSecretRef unless ref is a well-formed reference with the prefix.
func CheckSecretRef(ref string) error {
	if !secretRef.MatchString(ref) {
		return ErrBadSecretRef
	}
	return nil
}

// ResolveSecret is a source's credential: opened from the store, or read from the environment.
func ResolveSecret(src *store.ConnectorSource, s *Sealer, getenv func(string) string) ([]byte, error) {
	if src.SecretRef != "" {
		m := secretRef.FindStringSubmatch(src.SecretRef)
		if m == nil {
			return nil, ErrBadSecretRef
		}
		v := getenv(m[1])
		if v == "" {
			return nil, fmt.Errorf("%w: %s", ErrMissingSecretRef, m[1])
		}
		return []byte(v), nil
	}
	return s.Open(src.SecretSealed)
}
