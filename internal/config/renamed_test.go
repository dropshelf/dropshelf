package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAnOldKeyFailsNamingTheNewOne(t *testing.T) {
	_, err := Parse([]byte("limits:\n  maxSitesPerUser: 5\n"), noEnv)
	require.ErrorContains(t, err, "limits.maxSitesPerUser was renamed to limits.maxDropsPerUser")
}

func TestAnOldNestedKeyFailsNamingTheNewOne(t *testing.T) {
	_, err := Parse([]byte("platform:\n  db:\n    maxDocsPerSite: 10\n"), noEnv)
	require.ErrorContains(t, err, "platform.db.maxDocsPerSite was renamed to platform.db.maxDocsPerDrop")
}

func TestOldAndNewKeysTogetherStillFailOnTheOld(t *testing.T) {
	_, err := Parse([]byte("limits:\n  maxSitesPerUser: 5\n  maxDropsPerUser: 5\n"), noEnv)
	require.ErrorContains(t, err, "limits.maxSitesPerUser was renamed")
}

func TestAnOldEnvVariableFailsNamingTheNewOne(t *testing.T) {
	require.Equal(t, "DROPSHELF_LIMITS_MAX_SITES_PER_USER", EnvName("limits", "maxSitesPerUser"))
	env := func(k string) (string, bool) {
		if k == "DROPSHELF_LIMITS_MAX_SITES_PER_USER" {
			return "5", true
		}
		return "", false
	}
	_, err := Parse(nil, env)
	require.ErrorContains(t, err, "DROPSHELF_LIMITS_MAX_SITES_PER_USER was renamed to DROPSHELF_LIMITS_MAX_DROPS_PER_USER")
}

func TestTheOldPlatformFilesKeyNamesTheNewOne(t *testing.T) {
	_, err := Parse([]byte("platform:\n  files:\n    enabled: true\n"), noEnv)
	require.ErrorContains(t, err, "platform.files.enabled was renamed to platform.assets.enabled")
}

func TestTheNewKeyIsRead(t *testing.T) {
	head := "server:\n  baseDomain: drop.example.com\n  publicBaseURL: https://drop.example.com\ndatabase: { url: \"postgres://dropshelf@localhost/dropshelf\" }\nstorage: { driver: fs }\nauth: { provider: none }\n"
	c, err := Parse([]byte(head+"limits:\n  maxDropsPerUser: 7\n"), noEnv)
	require.NoError(t, err)
	require.Equal(t, 7, c.Limits.MaxDropsPerUser)
}

// TestEveryRenamedKeyIsRefusedInFileAndEnvironment walks the whole table, so a typo in one row cannot
// leave an old key falling back to the decoder's generic error or, from the environment, to nothing.
func TestEveryRenamedKeyIsRefusedInFileAndEnvironment(t *testing.T) {
	for _, r := range renamed {
		// Every rename is site to drop, pinned to forever or files to assets and nothing else, which pins the old
		// column independently of itself: the new one is checked against the struct below.
		if strings.Contains(r.new, ".assets.") {
			require.Equal(t, strings.Replace(r.new, ".assets.", ".files.", 1), r.old)
		} else {
			require.Equal(t, strings.NewReplacer("Drop", "Site", "Forever", "Pinned").Replace(r.new), r.old)
		}
		oldPath, newPath := strings.Split(r.old, "."), strings.Split(r.new, ".")
		require.True(t, tagPathExists(reflect.TypeOf(Config{}), newPath), "%s names a real key", r.new)
		require.False(t, tagPathExists(reflect.TypeOf(Config{}), oldPath), "%s is no longer a key", r.old)

		doc := "x: 1\n"
		for i := len(oldPath) - 1; i >= 0; i-- {
			doc = oldPath[i] + ":\n" + indent(doc)
		}
		_, err := Parse([]byte(doc), noEnv)
		require.ErrorContains(t, err, r.old+" was renamed to "+r.new)

		oldEnv := EnvName(oldPath...)
		_, err = Parse(nil, func(k string) (string, bool) { return "1", k == oldEnv })
		require.ErrorContains(t, err, oldEnv+" was renamed to "+EnvName(newPath...))
	}
}

func indent(s string) string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = "  " + l
	}
	return strings.Join(lines, "\n") + "\n"
}

// tagPathExists reports whether path is a chain of yaml tags through t.
func tagPathExists(t reflect.Type, path []string) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if len(path) == 0 {
		return true
	}
	if t.Kind() != reflect.Struct {
		return false
	}
	for i := 0; i < t.NumField(); i++ {
		if strings.Split(t.Field(i).Tag.Get("yaml"), ",")[0] == path[0] {
			return tagPathExists(t.Field(i).Type, path[1:])
		}
	}
	return false
}

func TestAllowPinnedFailsNamingAllowForever(t *testing.T) {
	_, err := Parse([]byte("retention:\n  allowPinned: false\n"), noEnv)
	require.ErrorContains(t, err, "retention.allowPinned was renamed to retention.allowForever")

	require.Equal(t, "DROPSHELF_RETENTION_ALLOW_PINNED", EnvName("retention", "allowPinned"))
	env := func(k string) (string, bool) {
		if k == "DROPSHELF_RETENTION_ALLOW_PINNED" {
			return "false", true
		}
		return "", false
	}
	_, err = Parse(nil, env)
	require.ErrorContains(t, err, "DROPSHELF_RETENTION_ALLOW_PINNED was renamed to DROPSHELF_RETENTION_ALLOW_FOREVER")
}

func TestAllowForeverIsReadAndDefaultsOn(t *testing.T) {
	require.True(t, Default().Retention.AllowForever)
	head := "server:\n  baseDomain: drop.example.com\n  publicBaseURL: https://drop.example.com\ndatabase: { url: \"postgres://dropshelf@localhost/dropshelf\" }\nstorage: { driver: fs }\nauth: { provider: none }\n"
	c, err := Parse([]byte(head+"retention:\n  allowForever: false\n"), noEnv)
	require.NoError(t, err)
	require.False(t, c.Retention.AllowForever)
}
