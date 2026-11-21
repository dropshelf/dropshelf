package connector

import "sort"

// AccessMode is a rule a source that signs each member in carries about whose connection its calls
// run on. Which connection serves a call is the access resolver's answer (ResolveAccess); a mode is
// the name an admin picks for the source.
type AccessMode struct {
	Name string
	// Describe says what the mode does, for the agent tools and errors.
	Describe string
}

// AccessOwn is the access mode in which a call runs on each visitor's own connection. A source has
// it unless it says otherwise.
const AccessOwn = "own"

// accessModes is filled from init and only read after, so it takes no lock.
var accessModes = map[string]AccessMode{}

// RegisterAccessMode adds an access mode; a name registered twice panics.
func RegisterAccessMode(m AccessMode) {
	if _, dup := accessModes[m.Name]; dup {
		panic("connector: access mode " + m.Name + " is already registered")
	}
	accessModes[m.Name] = m
}

// LookupAccessMode returns the registered access mode named name.
func LookupAccessMode(name string) (AccessMode, bool) {
	m, ok := accessModes[name]
	return m, ok
}

// AccessModeNames are the registered access modes, sorted, the own mode first.
func AccessModeNames() []string {
	out := make([]string, 0, len(accessModes))
	for n := range accessModes {
		if n != AccessOwn {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	if _, ok := accessModes[AccessOwn]; ok {
		out = append([]string{AccessOwn}, out...)
	}
	return out
}

func init() {
	RegisterAccessMode(AccessMode{Name: AccessOwn, Describe: "a call runs with each visitor's own access"})
}
