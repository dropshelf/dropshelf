// Package slug validates and generates drop names (spec section 9.5).
package slug

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

var (
	ErrInvalid  = errors.New("slug must be 1 to 53 lowercase letters, digits or hyphens, not starting or ending with a hyphen, without --")
	ErrReserved = errors.New("slug is reserved")
)

var pattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,51}[a-z0-9])?$`)

// Validate checks the pattern only.
func Validate(s string) error {
	if !pattern.MatchString(s) || strings.Contains(s, "--") {
		return ErrInvalid
	}
	return nil
}

// Checker validates the pattern and the reserved list.
type Checker struct{ reserved map[string]bool }

// NewChecker builds a case-insensitive reserved set.
func NewChecker(reserved []string) *Checker {
	m := make(map[string]bool, len(reserved))
	for _, r := range reserved {
		m[strings.ToLower(strings.TrimSpace(r))] = true
	}
	return &Checker{reserved: m}
}

// Check returns ErrInvalid, ErrReserved or nil.
func (c *Checker) Check(s string) error {
	if err := Validate(s); err != nil {
		return err
	}
	if c.reserved[s] {
		return ErrReserved
	}
	return nil
}

// Reason maps Check's result to the API's availability reason strings.
func (c *Checker) Reason(s string) string {
	switch err := c.Check(s); {
	case errors.Is(err, ErrInvalid):
		return "invalid"
	case errors.Is(err, ErrReserved):
		return "reserved"
	default:
		return ""
	}
}

// Generate returns adjective-noun-NN from the word lists using the given randomness source.
func Generate(r io.Reader) string {
	var buf [6]byte
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		panic(fmt.Sprintf("slug: random source failed: %v", err))
	}
	a := adjectives[int(binary.BigEndian.Uint16(buf[0:2]))%len(adjectives)]
	n := nouns[int(binary.BigEndian.Uint16(buf[2:4]))%len(nouns)]
	num := int(binary.BigEndian.Uint16(buf[4:6])) % 100
	return fmt.Sprintf("%s-%s-%02d", a, n, num)
}
