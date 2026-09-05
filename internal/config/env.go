package config

import (
	"encoding"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

const envPrefix = "DROPSHELF_"

// EnvName derives the override variable for a config path: server.baseDomain -> DROPSHELF_SERVER_BASE_DOMAIN.
func EnvName(path ...string) string {
	parts := make([]string, 0, len(path))
	for _, p := range path {
		parts = append(parts, splitCamel(p))
	}
	return envPrefix + strings.ToUpper(strings.Join(parts, "_"))
}

// splitCamel inserts _ at word boundaries, keeping acronyms together: publicBaseURL -> public_Base_URL.
func splitCamel(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		if i > 0 && unicode.IsUpper(r) {
			prev := rs[i-1]
			nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

// applyEnv walks the struct and overrides every leaf whose derived variable is set.
func applyEnv(c *Config, lookupEnv func(string) (string, bool)) error {
	return walk(reflect.ValueOf(c).Elem(), nil, lookupEnv)
}

func walk(v reflect.Value, path []string, lookupEnv func(string) (string, bool)) error {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		fv := v.Field(i)
		p := append(append([]string{}, path...), tag)
		if fv.Kind() == reflect.Struct && !implementsText(fv) {
			if err := walk(fv, p, lookupEnv); err != nil {
				return err
			}
			continue
		}
		name := EnvName(p...)
		raw, ok := lookupEnv(name)
		if !ok {
			continue
		}
		if err := setLeaf(fv, raw); err != nil {
			return fmt.Errorf("config: %s: %w", name, err)
		}
	}
	return nil
}

func implementsText(v reflect.Value) bool {
	_, ok := v.Addr().Interface().(encoding.TextUnmarshaler)
	return ok
}

func setLeaf(fv reflect.Value, raw string) error {
	if u, ok := fv.Addr().Interface().(encoding.TextUnmarshaler); ok {
		return u.UnmarshalText([]byte(raw))
	}
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		fv.SetBool(b)
	case reflect.Int, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return err
		}
		fv.SetInt(n)
	case reflect.Slice:
		items := splitCSV(raw)
		out := reflect.MakeSlice(fv.Type(), 0, len(items))
		for _, it := range items {
			elem := reflect.New(fv.Type().Elem()).Elem()
			if err := setLeaf(elem, it); err != nil {
				return err
			}
			out = reflect.Append(out, elem)
		}
		fv.Set(out)
	default:
		return fmt.Errorf("unsupported config type %s", fv.Type())
	}
	return nil
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}
