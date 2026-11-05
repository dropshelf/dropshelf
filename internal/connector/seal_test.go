package connector

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

const (
	keyA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	keyB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestSealRoundTripAndRotation(t *testing.T) {
	a, err := NewSealer([]string{keyA})
	require.NoError(t, err)
	sealed, err := a.Seal([]byte("pa55word"))
	require.NoError(t, err)
	require.NotContains(t, string(sealed), "pa55word")

	got, err := a.Open(sealed)
	require.NoError(t, err)
	require.Equal(t, []byte("pa55word"), got)

	rotated, err := NewSealer([]string{keyB, keyA})
	require.NoError(t, err)
	got, err = rotated.Open(sealed)
	require.NoError(t, err, "every key opens")
	require.Equal(t, []byte("pa55word"), got)
	resealed, err := rotated.Seal(got)
	require.NoError(t, err)
	_, err = a.Open(resealed)
	require.Error(t, err, "the first key seals, and A alone cannot open it")

	_, err = a.Open([]byte("garbage"))
	require.Error(t, err)
	_, err = NewSealer(nil)
	require.Error(t, err)
	_, err = NewSealer([]string{"short"})
	require.Error(t, err)
}

func TestSecretRefMustCarryThePrefix(t *testing.T) {
	s, err := NewSealer([]string{keyA})
	require.NoError(t, err)
	env := map[string]string{"DROPSHELF_SESSION_SECRET": "session", "DROPSHELF_CONNECTOR_SALES": "from-env"}
	getenv := func(k string) string { return env[k] }

	_, err = ResolveSecret(&store.ConnectorSource{SecretRef: "${DROPSHELF_SESSION_SECRET}"}, s, getenv)
	require.ErrorIs(t, err, ErrBadSecretRef)
	_, err = ResolveSecret(&store.ConnectorSource{SecretRef: "DROPSHELF_CONNECTOR_SALES"}, s, getenv)
	require.ErrorIs(t, err, ErrBadSecretRef, "a ref is ${NAME}")
	_, err = ResolveSecret(&store.ConnectorSource{SecretRef: "${DROPSHELF_CONNECTOR_X}"}, s, getenv)
	require.ErrorIs(t, err, ErrMissingSecretRef)
	got, err := ResolveSecret(&store.ConnectorSource{SecretRef: "${DROPSHELF_CONNECTOR_SALES}"}, s, getenv)
	require.NoError(t, err)
	require.Equal(t, []byte("from-env"), got)

	sealed, err := s.Seal([]byte("in-db"))
	require.NoError(t, err)
	got, err = ResolveSecret(&store.ConnectorSource{SecretSealed: sealed}, s, getenv)
	require.NoError(t, err)
	require.Equal(t, []byte("in-db"), got)

	_, err = ResolveSecret(&store.ConnectorSource{SecretSealed: sealed}, nil, getenv)
	require.Error(t, err, "no sealer, as with connectors off, is an error and not a panic")

	binary := []byte{0xff, 0x00, 0xfe, 'x'}
	sb, err := s.Seal(binary)
	require.NoError(t, err)
	got, err = s.Open(sb)
	require.NoError(t, err)
	require.Equal(t, binary, got, "bytes survive, not only text")

	require.True(t, IsSecretRef("${DROPSHELF_CONNECTOR_A}"))
	require.False(t, IsSecretRef("hunter2"))
}
