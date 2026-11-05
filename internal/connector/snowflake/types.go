package snowflake

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// typeOf is a column's portable type from Snowflake's type name, as gosnowflake reports it for a
// result (FIXED, REAL, TEXT) or INFORMATION_SCHEMA spells it (NUMBER, FLOAT, VARCHAR), and its scale:
// a number with no scale is an integer.
func typeOf(dbType string, scale int64) connector.ColumnType {
	switch strings.ToUpper(dbType) {
	case "FIXED", "NUMBER", "DECIMAL", "NUMERIC", "INT", "INTEGER", "BIGINT", "SMALLINT", "TINYINT", "BYTEINT":
		if scale == 0 {
			return connector.TypeInt
		}
		return connector.TypeNumber
	case "REAL", "FLOAT", "FLOAT4", "FLOAT8", "DOUBLE", "DOUBLE PRECISION", "DECFLOAT":
		return connector.TypeNumber
	case "BOOLEAN":
		return connector.TypeBool
	case "DATE":
		return connector.TypeDate
	case "TIMESTAMP", "TIMESTAMP_NTZ", "TIMESTAMP_LTZ", "TIMESTAMP_TZ", "DATETIME":
		return connector.TypeTimestamp
	case "VARIANT", "OBJECT", "ARRAY":
		return connector.TypeJSON
	case "BINARY", "VARBINARY":
		return connector.TypeBytes
	}
	return connector.TypeString
}

// typeOfDeclared is typeOf for a type written with its precision, NUMBER(38,2) or TIMESTAMP_TZ(9).
func typeOfDeclared(declared string) connector.ColumnType {
	name, args, _ := strings.Cut(declared, "(")
	var scale int64
	if _, s, ok := strings.Cut(strings.TrimSuffix(args, ")"), ","); ok {
		scale, _ = strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	}
	return typeOf(strings.TrimSpace(name), scale)
}

// maxSafe is the largest integer JavaScript represents exactly.
const maxSafe = 1<<53 - 1

// portable turns what gosnowflake scanned into what the runtime encodes (design section 9), whatever
// Go type it chose for the column: integers in JavaScript's safe range as int64 and beyond it as
// strings, decimals as strings, dates as YYYY-MM-DD, timestamps as UTC times, semi-structured values
// as raw JSON and binary as bytes.
func portable(typ connector.ColumnType, v any) any {
	if v == nil {
		return nil
	}
	switch typ {
	case connector.TypeInt:
		return integer(v)
	case connector.TypeNumber:
		switch x := v.(type) {
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return strconv.FormatFloat(x, 'g', -1, 64)
			}
			return x
		case float32:
			return portable(typ, float64(x))
		case *big.Float:
			return x.Text('f', -1)
		}
		return text(v)
	case connector.TypeBool:
		switch x := v.(type) {
		case bool:
			return x
		case string:
			if b, err := strconv.ParseBool(x); err == nil {
				return b
			}
		}
		return text(v)
	case connector.TypeDate:
		if t, ok := v.(time.Time); ok {
			return t.Format(time.DateOnly)
		}
		return text(v)
	case connector.TypeTimestamp:
		switch x := v.(type) {
		case time.Time:
			return x.UTC()
		case string:
			if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
				return t.UTC()
			}
		}
		return text(v)
	case connector.TypeJSON:
		switch x := v.(type) {
		case string:
			return json.RawMessage(x)
		case []byte:
			return json.RawMessage(x)
		}
		return text(v)
	case connector.TypeBytes:
		switch x := v.(type) {
		case []byte:
			return x
		case string:
			if b, err := hex.DecodeString(x); err == nil {
				return b
			}
		}
		return text(v)
	}
	if t, ok := v.(time.Time); ok {
		// A TIME column, which has no portable type of its own.
		return t.Format(time.TimeOnly)
	}
	return text(v)
}

func integer(v any) any {
	var s string
	switch x := v.(type) {
	case int64:
		if x > maxSafe || x < -maxSafe {
			return strconv.FormatInt(x, 10)
		}
		return x
	case int:
		return integer(int64(x))
	case *big.Int:
		s = x.String()
	case string:
		s = x
	default:
		s = text(v)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n > maxSafe || n < -maxSafe {
		return s
	}
	return n
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case fmt.Stringer:
		return x.String()
	}
	return fmt.Sprint(v)
}
