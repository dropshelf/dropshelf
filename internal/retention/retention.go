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
var ErrInvalid = errors.New("retention must be Nd (1 to maxCustom days) or pinned")

// Policy is a number of days after the last deploy, or pinned when Days is nil.
type Policy struct{ Days *int }

// Rules are the instance limits.
type Rules struct {
	Default     int
	MaxCustom   int
	AllowPinned bool
}

// RulesFrom converts the config section.
func RulesFrom(c config.RetentionConfig) Rules {
	return Rules{
		Default:     int(c.Default.D() / (24 * time.Hour)),
		MaxCustom:   int(c.MaxCustom.D() / (24 * time.Hour)),
		AllowPinned: c.AllowPinned,
	}
}

// Parse accepts "" for the default, "Nd", or "pinned".
func (r Rules) Parse(s string) (Policy, error) {
	if s == "" {
		d := r.Default
		return Policy{Days: &d}, nil
	}
	if s == "pinned" {
		if !r.AllowPinned {
			return Policy{}, fmt.Errorf("%w: pinned sites are disabled", ErrInvalid)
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

// String renders "Nd" or "pinned".
func (p Policy) String() string {
	if p.Days == nil {
		return "pinned"
	}
	return fmt.Sprintf("%dd", *p.Days)
}

// ExpiresAt is now plus the policy, or nil when pinned.
func (p Policy) ExpiresAt(now time.Time) *time.Time {
	if p.Days == nil {
		return nil
	}
	t := now.Add(time.Duration(*p.Days) * 24 * time.Hour)
	return &t
}
