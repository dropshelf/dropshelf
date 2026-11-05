// Package retention parses retention policies (spec section 9.4).
package retention

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/config"
)

// ErrInvalid is returned for unparseable or out-of-range values.
var ErrInvalid = errors.New("retention must be Nd (1 to maxCustom days) or forever")

// Policy is a number of days after the last deploy, or forever when Days is nil.
type Policy struct{ Days *int }

// Rules are the instance limits.
type Rules struct {
	Default      int
	MaxCustom    int
	AllowForever bool
}

// RulesFrom converts the config section.
func RulesFrom(c config.RetentionConfig) Rules {
	return Rules{
		Default:      int(c.Default.D() / (24 * time.Hour)),
		MaxCustom:    int(c.MaxCustom.D() / (24 * time.Hour)),
		AllowForever: c.AllowForever,
	}
}

// Parse accepts "" for the default, "Nd", or "forever".
func (r Rules) Parse(s string) (Policy, error) {
	if s == "" {
		d := r.Default
		return Policy{Days: &d}, nil
	}
	// The value was called pinned before the first tag (design 2026-10-03). It is refused by name,
	// before the instance switch is consulted, so a script or an agent written against the old docs
	// learns the new word from the error instead of chasing a setting.
	if s == "pinned" {
		return Policy{}, fmt.Errorf(`%w: retention "pinned" was renamed to "forever"`, ErrInvalid)
	}
	if s == "forever" {
		if !r.AllowForever {
			return Policy{}, fmt.Errorf("%w: drops that never expire are disabled on this instance", ErrInvalid)
		}
		return Policy{}, nil
	}
	if !strings.HasSuffix(s, "d") {
		return Policy{}, ErrInvalid
	}
	n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
	if err != nil || n < 1 || n > r.MaxCustom {
		return Policy{}, fmt.Errorf("%w: got %q, max %dd", ErrInvalid, s, r.MaxCustom)
	}
	return Policy{Days: &n}, nil
}

// FromDays rebuilds a Policy from a stored value.
func FromDays(days *int) Policy { return Policy{Days: days} }

// String renders "Nd" or "forever".
func (p Policy) String() string {
	if p.Days == nil {
		return "forever"
	}
	return fmt.Sprintf("%dd", *p.Days)
}

// ExpiresAt is now plus the policy, or nil when forever.
func (p Policy) ExpiresAt(now time.Time) *time.Time {
	if p.Days == nil {
		return nil
	}
	t := now.Add(time.Duration(*p.Days) * 24 * time.Hour)
	return &t
}
