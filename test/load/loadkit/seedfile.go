package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// SeedFile is what the seeder leaves for the rest of the run: who the members are and how each
// proves it, and which drops are worth asking for. data.js reads it as JSON, so the field names
// below are that script's as well.
type SeedFile struct {
	// Base is the control plane's URL. A drop is asked for at the same address, with its own name
	// in the Host header, as test/load/lib.js explains.
	Base string `json:"base"`
	// Metrics is the metrics listener's URL, for the capture.
	Metrics string `json:"metrics"`
	// Admin is the one member who is an admin, for the admin listings.
	Admin   SeedMember   `json:"admin"`
	Members []SeedMember `json:"members"`
	// Public, Restricted and Data are drops published through the API, so they serve real files.
	Public     []string      `json:"public"`
	Restricted []SeedGranted `json:"restricted"`
	Data       []SeedData    `json:"data"`
	// Filler is every drop that exists only as rows, for the listings and their comments. They are
	// never asked for on a drop host.
	Filler []string `json:"filler"`
	// Files are the paths every published drop serves beside its page.
	Files []string `json:"files"`
}

// SeedMember is one member and the three ways the run presents them: a token, as an agent does, and
// the two cookies a browser holds after signing in.
type SeedMember struct {
	ID      string `json:"id"`
	Email   string `json:"email"`
	Token   string `json:"token"`
	Session string `json:"session"`
	Visitor string `json:"visitor"`
}

// SeedGranted is a restricted drop and the members added to it, as indexes into Members. None of
// them owns the drop and none is an admin, so each request they make is decided by the grant.
type SeedGranted struct {
	Slug    string `json:"slug"`
	Viewers []int  `json:"viewers"`
}

// SeedData is a drop with documents, and the collection they are in.
type SeedData struct {
	Slug       string `json:"slug"`
	Collection string `json:"collection"`
}

// writeSeedFile writes f as indented JSON, readable by a person checking what a run will use. It
// holds tokens and cookies for the load stack only, and the path it is written to is ignored by git.
func writeSeedFile(path string, f *SeedFile) error {
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

func readSeedFile(path string) (*SeedFile, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s does not exist: run loadkit seed (make load-data does) against a started load stack first", path)
	}
	if err != nil {
		return nil, err
	}
	var f SeedFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &f, nil
}
