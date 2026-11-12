package config

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// renamed are the keys renamed before the first tag (design 2026-10-02 section 4.7 and design
// 2026-10-03). A configuration that still names one fails at startup with the new name, rather than
// with the decoder's generic unknown field or, for an environment variable, not at all. Delete this
// table at 2.0.
var renamed = []struct{ old, new string }{
	{"limits.maxSitesPerUser", "limits.maxDropsPerUser"},
	{"platform.db.maxCollectionsPerSite", "platform.db.maxCollectionsPerDrop"},
	{"platform.db.maxDocsPerSite", "platform.db.maxDocsPerDrop"},
	{"platform.db.maxDocsPerMemberPerSite", "platform.db.maxDocsPerMemberPerDrop"},
	{"platform.db.maxBytesPerSite", "platform.db.maxBytesPerDrop"},
	{"platform.db.maxSubscribersPerSite", "platform.db.maxSubscribersPerDrop"},
	{"retention.allowPinned", "retention.allowForever"},
	{"platform.files.enabled", "platform.assets.enabled"},
	{"platform.files.maxFileBytes", "platform.assets.maxFileBytes"},
	{"platform.files.maxBytesPerDrop", "platform.assets.maxBytesPerDrop"},
	{"platform.files.writesPerMinutePerMember", "platform.assets.writesPerMinutePerMember"},
}

// checkRenamed refuses a configuration that names a renamed key in the YAML text or in the
// environment. It runs before decoding, so its message wins over the decoder's.
func checkRenamed(text []byte, lookupEnv func(string) (string, bool)) error {
	var root map[string]any
	// A malformed document is the decoder's to report, in its own words.
	_ = yaml.Unmarshal(text, &root)
	for _, r := range renamed {
		oldPath, newPath := strings.Split(r.old, "."), strings.Split(r.new, ".")
		if hasPath(root, oldPath) {
			return fmt.Errorf("config: %s was renamed to %s", r.old, r.new)
		}
		if _, ok := lookupEnv(EnvName(oldPath...)); ok {
			return fmt.Errorf("config: %s was renamed to %s", EnvName(oldPath...), EnvName(newPath...))
		}
	}
	return nil
}

func hasPath(m map[string]any, path []string) bool {
	v, ok := m[path[0]]
	if !ok {
		return false
	}
	if len(path) == 1 {
		return true
	}
	next, ok := v.(map[string]any)
	return ok && hasPath(next, path[1:])
}
