// Package config loads and validates the dropshelf configuration file.
package config

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Bytes is a byte count that parses human sizes with binary units: 100MB is 100 MiB.
type Bytes int64

var byteUnits = map[string]int64{
	"": 1, "b": 1,
	"k": 1 << 10, "kb": 1 << 10, "kib": 1 << 10,
	"m": 1 << 20, "mb": 1 << 20, "mib": 1 << 20,
	"g": 1 << 30, "gb": 1 << 30, "gib": 1 << 30,
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (b *Bytes) UnmarshalText(text []byte) error {
	s := strings.ToLower(strings.TrimSpace(string(text)))
	if s == "" {
		return errors.New("size: empty value")
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	num, unit := s[:i], strings.TrimSpace(s[i:])
	if num == "" {
		return fmt.Errorf("size %q: missing number", text)
	}
	mult, ok := byteUnits[unit]
	if !ok {
		return fmt.Errorf("size %q: unknown unit %q (use KB, MB or GB)", text, unit)
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil {
		return fmt.Errorf("size %q: %w", text, err)
	}
	if n > math.MaxInt64/mult {
		return fmt.Errorf("size %q: too large", text)
	}
	*b = Bytes(n * mult)
	return nil
}

// MarshalText writes the size as String does, which UnmarshalText reads back, so a marshalled
// configuration reads like the file it came from: 100MB rather than 104857600.
func (b Bytes) MarshalText() ([]byte, error) { return []byte(b.String()), nil }

// String renders whole binary units when exact, else the raw count.
func (b Bytes) String() string {
	n := int64(b)
	for _, u := range []struct {
		suffix string
		size   int64
	}{{"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}} {
		if n != 0 && n%u.size == 0 {
			return fmt.Sprintf("%d%s", n/u.size, u.suffix)
		}
	}
	return strconv.FormatInt(n, 10)
}

// Duration parses Go durations plus a d suffix meaning 24 hours. Negative values are rejected.
type Duration time.Duration

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(text []byte) error {
	s := strings.TrimSpace(string(text))
	if s == "" {
		return errors.New("duration: empty value")
	}
	if strings.HasSuffix(s, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || days < 0 {
			return fmt.Errorf("duration %q: expected a whole number of days", text)
		}
		if days > int(math.MaxInt64/(24*time.Hour)) {
			return fmt.Errorf("duration %q: too large", text)
		}
		*d = Duration(time.Duration(days) * 24 * time.Hour)
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("duration %q: %w", text, err)
	}
	if v < 0 {
		return fmt.Errorf("duration %q: must not be negative", text)
	}
	*d = Duration(v)
	return nil
}

// D returns the underlying time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// MarshalText writes the duration as String does, which UnmarshalText reads back: 7d and 2m0s rather
// than nanoseconds.
func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// String renders whole days as Nd, otherwise Go's format.
func (d Duration) String() string {
	v := time.Duration(d)
	if v != 0 && v%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", int64(v/(24*time.Hour)))
	}
	return v.String()
}
