package connector

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
)

// encoder is the RowWriter the runtime hands a driver: it writes {"columns":[...],"rows":[...]} as
// the rows arrive and stops the run with ErrTooLarge once the answer passes maxBytes (design
// section 9). Values are the portable ones drivers deliver.
type encoder struct {
	buf      bytes.Buffer
	maxBytes int64
	rows     int
	cols     bool
}

func newEncoder(maxBytes int64) *encoder {
	e := &encoder{maxBytes: maxBytes}
	return e
}

func (e *encoder) Columns(cols []Column) error {
	if e.cols {
		return nil
	}
	e.cols = true
	if cols == nil {
		cols = []Column{}
	}
	b, err := json.Marshal(cols)
	if err != nil {
		return err
	}
	e.buf.WriteString(`{"columns":`)
	e.buf.Write(b)
	e.buf.WriteString(`,"rows":[`)
	return e.check()
}

func (e *encoder) Row(vals []any) error {
	if !e.cols {
		return errors.New("connector: a driver sent a row before its columns")
	}
	if e.rows > 0 {
		e.buf.WriteByte(',')
	}
	e.rows++
	e.buf.WriteByte('[')
	for i, v := range vals {
		if i > 0 {
			e.buf.WriteByte(',')
		}
		if err := writeValue(&e.buf, v); err != nil {
			return err
		}
	}
	e.buf.WriteByte(']')
	return e.check()
}

func (e *encoder) check() error {
	if e.maxBytes > 0 && int64(e.buf.Len()) > e.maxBytes {
		return ErrTooLarge
	}
	return nil
}

// body is the finished answer.
func (e *encoder) body() []byte {
	if !e.cols {
		_ = e.Columns(nil)
	}
	out := make([]byte, 0, e.buf.Len()+2)
	out = append(out, e.buf.Bytes()...)
	return append(out, ']', '}')
}

func writeValue(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		buf.WriteString(strconv.FormatBool(x))
	case int64:
		buf.WriteString(strconv.FormatInt(x, 10))
	case float64:
		// JSON has no NaN or infinities; they travel as strings, as numerics do.
		if math.IsNaN(x) || math.IsInf(x, 0) {
			buf.WriteString(`"` + strconv.FormatFloat(x, 'g', -1, 64) + `"`)
			return nil
		}
		buf.WriteString(strconv.FormatFloat(x, 'g', -1, 64))
	case string:
		b, _ := json.Marshal(x)
		buf.Write(b)
	case time.Time:
		buf.WriteString(`"` + x.UTC().Format(time.RFC3339Nano) + `"`)
	case json.RawMessage:
		if !json.Valid(x) {
			b, _ := json.Marshal(string(x))
			buf.Write(b)
			return nil
		}
		buf.Write(bytes.TrimSpace(x))
	case []byte:
		buf.WriteString(`"` + base64.StdEncoding.EncodeToString(x) + `"`)
	default:
		return fmt.Errorf("connector: a driver delivered %T, which is not a portable value", v)
	}
	return nil
}
