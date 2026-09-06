package sqlite

import (
	"database/sql"
	"fmt"
	"time"
)

// layout is the fixed-width UTC encoding every timestamp uses, so text comparison is time comparison.
const layout = "2006-01-02T15:04:05.000Z"

func enc(t time.Time) string { return t.UTC().Format(layout) }

func encPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return enc(*t)
}

func dec(s string) (time.Time, error) {
	t, err := time.Parse(layout, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("sqlite: bad timestamp %q: %w", s, err)
	}
	return t, nil
}

func decNull(ns sql.NullString) (*time.Time, error) {
	if !ns.Valid {
		return nil, nil
	}
	t, err := dec(ns.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullStrPtr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}
