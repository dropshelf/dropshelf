package cli

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Under --json a failing command prints one document on stdout, {"error": {...}}, so an agent reads
// one stream whatever happened (design 2026-11-14 section 4). The line on stderr stays for people.

// detailedError is an error that carries what the command found, for the error document's details.
type detailedError struct {
	err     error
	details map[string]any
}

func (d *detailedError) Error() string { return d.err.Error() }
func (d *detailedError) Unwrap() error { return d.err }

// detailed is err with details for the error document; nil err stays nil.
func detailed(err error, details map[string]any) error {
	if err == nil {
		return nil
	}
	return &detailedError{err: err, details: details}
}

// errorCode is an exit code's name in the error document.
func errorCode(exit int) string {
	switch exit {
	case ExitUsage:
		return "usage"
	case ExitSignIn:
		return "sign_in"
	case ExitConflict:
		return "conflict"
	case ExitLimit:
		return "limit"
	case ExitFeatureOff:
		return "feature_off"
	}
	return "failure"
}

// jsonRequested is whether the command line asks for --json, found before parsing so a flag error
// that comes before it is reported as JSON too.
func jsonRequested(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || name != "json" {
			continue
		}
		return !hasValue || value == "true" || value == "1"
	}
	return false
}

// writeErrorDoc writes the error document for err, whose exit code is exit and whose words are msg.
func writeErrorDoc(w io.Writer, err error, exit int, msg string) {
	doc := map[string]any{"code": errorCode(exit), "exit": exit, "message": msg}
	var d *detailedError
	if errors.As(err, &d) && len(d.details) > 0 {
		doc["details"] = d.details
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(map[string]any{"error": doc})
}
