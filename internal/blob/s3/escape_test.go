package s3

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestEscapeKeyEscapesPlus: S3 reads x-amz-copy-source as a URL and a bare + in it as a space, so a
// key holding + would copy from a key that does not exist.
func TestEscapeKeyEscapesPlus(t *testing.T) {
	require.Equal(t, "drops/a/1/c%2B%2B.txt", escapeKey("drops/a/1/c++.txt"))
	require.Equal(t, "drops/a/1/two%20words%25.txt", escapeKey("drops/a/1/two words%.txt"))
	require.Equal(t, "drops/a/1/%C3%A6%C3%B8.txt", escapeKey("drops/a/1/æø.txt"))
}
