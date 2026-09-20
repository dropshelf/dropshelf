package slug

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// rnd is the randomness every case here draws from. The byte pattern itself is arbitrary, but it is
// fixed, and that is the point: a suggester fed the same bytes produces the same names every run, so
// the cases further down can name the exact strings they expect instead of describing their shape.
// Change these bytes and those expected slices have to be recomputed, which is the trade made
// deliberately: numbers that could not drift are worth more here than a pattern nobody has to touch.
var rnd = bytes.Repeat([]byte{0x3a, 0x91, 0xc4, 0x07, 0x5e, 0xb2}, 32)

func free(context.Context, []string) (map[string]bool, error) { return map[string]bool{}, nil }

func TestSuggestIsTheNameWithANumber(t *testing.T) {
	c := NewChecker([]string{"admin"})
	got, err := Suggest(context.Background(), "lunch-votes", c, free, bytes.NewReader(rnd))
	require.NoError(t, err)
	require.Len(t, got, 3)
	pattern := regexp.MustCompile(`^lunch-votes-[1-9][0-9]{0,2}$`)
	for _, s := range got {
		require.Regexp(t, pattern, s, "numbers only, never a word")
		require.NoError(t, Validate(s))
	}
	// Shortest number first: a one-digit suggestion is never listed after a two-digit one.
	for i := 1; i < len(got); i++ {
		require.LessOrEqual(t, len(got[i-1]), len(got[i]), "%v is not ordered shortest first", got)
	}
}

func TestSuggestKeepsTrailingDigitsAndSkipsTakenAndReserved(t *testing.T) {
	c := NewChecker([]string{"report-2024-1", "report-2024-2", "report-2024-3", "report-2024-4", "report-2024-5", "report-2024-6", "report-2024-7", "report-2024-8", "report-2024-9"})
	taken := func(_ context.Context, cands []string) (map[string]bool, error) {
		out := map[string]bool{}
		for _, s := range cands {
			if len(s) == len("report-2024-10") { // every two-digit candidate is taken
				out[s] = true
			}
		}
		return out, nil
	}
	got, err := Suggest(context.Background(), "report-2024", c, taken, bytes.NewReader(rnd))
	require.NoError(t, err)
	require.NotEmpty(t, got)
	for _, s := range got {
		require.True(t, strings.HasPrefix(s, "report-2024-"), "the year the reader typed is kept: %s", s)
		require.Len(t, s, len("report-2024-100"), "one-digit ones are reserved and two-digit ones are taken, so only three-digit numbers remain: %s", s)
	}
}

func TestSuggestTrimsToTheLimit(t *testing.T) {
	base := strings.Repeat("a", 51) + "-b" // 53 characters, the maximum
	got, err := Suggest(context.Background(), base, NewChecker(nil), free, bytes.NewReader(rnd))
	require.NoError(t, err)
	require.NotEmpty(t, got)
	for _, s := range got {
		require.LessOrEqual(t, len(s), MaxLen)
		require.NoError(t, Validate(s), "trimming never leaves a hyphen before the number: %s", s)
	}
}

func TestSuggestReportsAStoreFailure(t *testing.T) {
	broken := func(context.Context, []string) (map[string]bool, error) { return nil, context.DeadlineExceeded }
	_, err := Suggest(context.Background(), "x", NewChecker(nil), broken, bytes.NewReader(rnd))
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// The cases above say what a suggestion looks like. The ones below pin down exactly which
// suggestions come out, because rnd is a fixed byte pattern and the drawing is deterministic: with
// the pattern read two bytes at a time as a big-endian number, the twelve draws yield the numbers
// 6, 9, 42, 63, 693, 783 and 942 after the repeats are dropped and the list is sorted. A test that
// only checked the shape of the output would still pass with the ordering reversed, the trim
// removed or four suggestions returned, so each rule gets an expected slice of its own here.

// expectedNums is that sorted list, the order every case below expects candidates to be offered in.
var expectedNums = []int{6, 9, 42, 63, 693, 783, 942}

func TestSuggestReturnsTheThreeSmallestFreeNumbers(t *testing.T) {
	got, err := Suggest(context.Background(), "lunch-votes", NewChecker(nil), free, bytes.NewReader(rnd))
	require.NoError(t, err)
	require.Equal(t, []string{"lunch-votes-6", "lunch-votes-9", "lunch-votes-42"}, got,
		"shortest first, and at most three of them")
}

// A taken candidate is dropped rather than offered, and the next free one takes its place, so the
// answer from exists decides the output rather than merely being consulted.
func TestSuggestSkipsExactlyWhatTheStoreReportsTaken(t *testing.T) {
	var asked []string
	taken := func(_ context.Context, cands []string) (map[string]bool, error) {
		asked = cands
		return map[string]bool{"lunch-votes-6": true, "lunch-votes-42": true}, nil
	}
	got, err := Suggest(context.Background(), "lunch-votes", NewChecker(nil), taken, bytes.NewReader(rnd))
	require.NoError(t, err)
	require.Equal(t, []string{"lunch-votes-9", "lunch-votes-63", "lunch-votes-693"}, got)

	want := make([]string, 0, len(expectedNums))
	for _, n := range expectedNums {
		want = append(want, "lunch-votes-"+strconv.Itoa(n))
	}
	require.Equal(t, want, asked, "every candidate is asked about in one call, in order")
}

// When the short numbers are all spoken for the suggester has to fall through to a longer span
// rather than giving up, which is the whole reason three spans are drawn from at once.
func TestSuggestFallsThroughToALongerSpanWhenTheShortOnesAreGone(t *testing.T) {
	taken := func(_ context.Context, cands []string) (map[string]bool, error) {
		out := map[string]bool{}
		for _, s := range cands {
			if len(s) < len("lunch-votes-100") { // every one and two-digit candidate is taken
				out[s] = true
			}
		}
		return out, nil
	}
	got, err := Suggest(context.Background(), "lunch-votes", NewChecker(nil), taken, bytes.NewReader(rnd))
	require.NoError(t, err)
	require.Equal(t, []string{"lunch-votes-693", "lunch-votes-783", "lunch-votes-942"}, got)
}

// Trimming is what keeps a long name inside the DNS label limit, and the trailing hyphen the cut
// can leave behind is what would make the result invalid. Both are pinned to exact strings: the
// base is 50 letters, a hyphen and two letters, so the cut for a one-digit number lands on the
// hyphen and has to take it with it.
func TestSuggestTrimsAndNeverLeavesADoubleHyphen(t *testing.T) {
	a50 := strings.Repeat("a", 50)
	base := a50 + "-bb" // 53 characters, the maximum
	got, err := Suggest(context.Background(), base, NewChecker(nil), free, bytes.NewReader(rnd))
	require.NoError(t, err)
	require.Equal(t, []string{a50 + "-6", a50 + "-9", a50 + "-42"}, got)
	for _, s := range got {
		require.LessOrEqual(t, len(s), MaxLen, s)
		require.NoError(t, Validate(s), s)
	}
}
