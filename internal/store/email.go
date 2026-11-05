package store

import "strings"

// CanonicalEmail is the one form an email address takes in the store: trimmed of surrounding space,
// then lowercased by Go's Unicode-aware strings.ToLower. It is idempotent, so a caller that has
// already canonicalised and one that has not reach the same value.
//
// Every driver applies it to the address it writes in Create and in UpdateProfile, and to the
// argument of GetByEmail. That is what makes UserRepo's promise true rather than approximate: a
// stored address is already canonical whatever form the caller passed, and every lookup compares
// canonical to canonical, so one address is one row for every input rather than only for ASCII.
//
// It lives in Go rather than in SQL because Postgres's lower() is locale-aware, so its answer for a
// non-ASCII local part depends on how the cluster was initialised. Folding in the store gives one
// answer everywhere, and the alternative, refusing non-ASCII addresses outright, would lock out
// legitimate ones.
func CanonicalEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
