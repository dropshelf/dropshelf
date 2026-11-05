package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/naming"
)

// TestNoConfigKeySaysSite is decision 0002 for the configuration: every YAML key, at every depth.
func TestNoConfigKeySaysSite(t *testing.T) {
	names := yamlKeys(reflect.TypeOf(Config{}))
	require.Empty(t, naming.Offenders(names), "a configuration key says site; see docs/decisions/0002")
}

func yamlKeys(t reflect.Type) []string {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		key := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if key == "-" {
			continue
		}
		if key != "" {
			out = append(out, key)
		}
		out = append(out, yamlKeys(f.Type)...)
	}
	return out
}
