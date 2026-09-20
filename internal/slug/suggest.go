package slug

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// MaxLen is the longest slug Validate accepts. A DNS label stops at 63 characters and a preview
// address is v<n>--<slug> in one label, so eight characters are reserved for the version (v plus up
// to 7 digits) and two for the separator, leaving 53 for the slug.
const MaxLen = 53

// suggestions is how many free names Suggest returns at most.
const suggestions = 3

// spans are the number ranges candidates are drawn from, shortest first, and perDraw how many from
// each. Twelve candidates checked in one query is cheap, and three free ones out of twelve is the
// common case by a wide margin.
var spans = [][2]int{{1, 9}, {10, 99}, {100, 999}}

const perDraw = 4

// Suggest answers a taken name with up to three free alternatives, each the name with a small
// random number on the end and nothing else (design 2026-09-14 section 7.1). Words are deliberately
// never added: a name is the one thing about a site a visitor reads before opening it, and
// lunch-votes-otter says something the reader did not mean. A base that already ends in digits keeps
// them and gets a further number. exists is asked once about every candidate, and its error is the
// caller's to handle: the availability answer is the point, the suggestions are a courtesy.
func Suggest(ctx context.Context, base string, c *Checker, exists func(context.Context, []string) (map[string]bool, error), rnd io.Reader) ([]string, error) {
	seen := map[int]bool{}
	nums := make([]int, 0, perDraw*len(spans))
	for _, span := range spans {
		for i := 0; i < perDraw; i++ {
			n := span[0] + randInt(rnd, span[1]-span[0]+1)
			if !seen[n] {
				seen[n] = true
				nums = append(nums, n)
			}
		}
	}
	sort.Ints(nums)
	cands := make([]string, 0, len(nums))
	for _, n := range nums {
		suffix := "-" + strconv.Itoa(n)
		b := base
		if len(b)+len(suffix) > MaxLen {
			b = strings.TrimRight(b[:MaxLen-len(suffix)], "-")
		}
		s := b + suffix
		if c.Check(s) == nil {
			cands = append(cands, s)
		}
	}
	taken, err := exists(ctx, cands)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, suggestions)
	for _, s := range cands {
		if taken[s] {
			continue
		}
		out = append(out, s)
		if len(out) == suggestions {
			break
		}
	}
	return out, nil
}

// randInt draws a number in [0, n) from rnd. A source that fails is a broken process, as Generate
// already treats it.
func randInt(rnd io.Reader, n int) int {
	var buf [2]byte
	if _, err := io.ReadFull(rnd, buf[:]); err != nil {
		panic(fmt.Sprintf("slug: random source failed: %v", err))
	}
	return int(binary.BigEndian.Uint16(buf[:])) % n
}
