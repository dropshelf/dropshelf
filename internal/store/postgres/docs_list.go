package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/docfilter"
	"github.com/dropshelf/dropshelf/internal/store"
)

// fieldKey is the SQL half of docfilter's total order (design section 5.4), over a jsonb value
// expression v: the type rank, the number when it is one (0 otherwise, so a row comparison never
// meets NULL), and the text COLLATE "C", which is what makes the order independent of the
// database's collation and equal to Go's code-point order. jsonb's own comparison would sort
// strings under the cluster's collation and is not used. A number's text is left empty, because
// jsonb keeps a number as written and 1.0 and 1 would otherwise differ on the third key where Go
// compares them numerically and finds them equal.
func fieldKey(v string) string {
	return fmt.Sprintf(`(CASE jsonb_typeof(%[1]s) WHEN 'null' THEN 0 WHEN 'boolean' THEN 1 WHEN 'number' THEN 2 WHEN 'string' THEN 3 WHEN 'array' THEN 4 ELSE 5 END, `+
		`COALESCE(CASE WHEN jsonb_typeof(%[1]s) = 'number' THEN (%[1]s #>> '{}')::numeric END, 0), `+
		`(CASE jsonb_typeof(%[1]s) WHEN 'string' THEN %[1]s #>> '{}' WHEN 'number' THEN '' ELSE %[1]s::text END) COLLATE "C")`, v)
}

// dataField is a document field as a jsonb value, with a missing key reading as null.
func dataField(param int) string { return fmt.Sprintf("COALESCE(data->$%d, 'null'::jsonb)", param) }

var sqlOps = map[string]string{"eq": "=", "ne": "<>", "gt": ">", "gte": ">=", "lt": "<", "lte": "<="}

var columnOf = map[string]string{"id": "id", "createdBy": "created_by", "updatedBy": "updated_by", "rev": "rev", "createdAt": "created_at", "updatedAt": "updated_at"}

// columnArg turns a column condition's JSON value into the parameter its column takes.
func columnArg(field string, v json.RawMessage) (any, error) {
	switch field {
	case "rev":
		var n int64
		err := json.Unmarshal(v, &n)
		return n, err
	case "createdAt", "updatedAt":
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return nil, err
		}
		return time.Parse(time.RFC3339Nano, s)
	default:
		var s string
		err := json.Unmarshal(v, &s)
		return s, err
	}
}

// condition renders one where condition, appending its parameters to args.
func condition(c store.DocCond, args *[]any) (string, error) {
	if col, ok := columnOf[c.Field]; ok {
		if c.Op == "in" {
			var items []json.RawMessage
			if err := json.Unmarshal(c.Value, &items); err != nil {
				return "", err
			}
			var vals []string
			for _, it := range items {
				a, err := columnArg(c.Field, it)
				if err != nil {
					return "", err
				}
				*args = append(*args, a)
				vals = append(vals, fmt.Sprintf("$%d", len(*args)))
			}
			if len(vals) == 0 {
				return "FALSE", nil
			}
			return col + " IN (" + strings.Join(vals, ", ") + ")", nil
		}
		a, err := columnArg(c.Field, c.Value)
		if err != nil {
			return "", err
		}
		*args = append(*args, a)
		return fmt.Sprintf("%s %s $%d", col, sqlOps[c.Op], len(*args)), nil
	}
	*args = append(*args, c.Field)
	field := fieldKey(dataField(len(*args)))
	if c.Op == "in" {
		*args = append(*args, string(c.Value))
		return fmt.Sprintf("EXISTS (SELECT 1 FROM jsonb_array_elements($%d::jsonb) AS e WHERE %s = %s)", len(*args), field, fieldKey("e.value")), nil
	}
	*args = append(*args, string(c.Value))
	return fmt.Sprintf("%s %s %s", field, sqlOps[c.Op], fieldKey(fmt.Sprintf("$%d::jsonb", len(*args)))), nil
}

// docCursor is a page boundary: the sort value of the last row, its id, and a hash of the query it
// was minted for, so a cursor presented with another query is refused rather than misapplied.
type docCursor struct {
	V  json.RawMessage `json:"v"`
	ID string          `json:"id"`
	H  string          `json:"h"`
}

func queryHash(q store.DocQuery) string {
	h := sha256.New()
	for _, c := range q.Where {
		_, _ = fmt.Fprintf(h, "%s|%s|%s;", c.Field, c.Op, string(c.Value))
	}
	_, _ = fmt.Fprintf(h, "%s|%v", q.OrderBy, q.Desc)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func encodeDocCursor(c docCursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeDocCursor(s, hash string) (docCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return docCursor{}, fmt.Errorf("%w: not base64url", store.ErrInvalidCursor)
	}
	var c docCursor
	if err := json.Unmarshal(b, &c); err != nil || c.ID == "" || len(c.V) == 0 {
		return docCursor{}, fmt.Errorf("%w: not a cursor", store.ErrInvalidCursor)
	}
	if c.H != hash {
		return docCursor{}, fmt.Errorf("%w: minted for another query", store.ErrInvalidCursor)
	}
	return c, nil
}

// sortValue is the JSON form of a row's sort key, for the cursor.
func sortValue(d *store.Doc, field string) json.RawMessage {
	if docfilter.IsColumn(field) {
		return columnValue(d, field)
	}
	fields, err := docfilter.Fields(d)
	if err != nil {
		return json.RawMessage("null")
	}
	if v, ok := fields[field]; ok {
		return v
	}
	return json.RawMessage("null")
}

func columnValue(d *store.Doc, field string) json.RawMessage {
	var v any
	switch field {
	case "rev":
		v = d.Rev
	case "createdAt":
		v = d.CreatedAt.UTC().Format(time.RFC3339Nano)
	default:
		v = d.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	b, _ := json.Marshal(v)
	return b
}

func (r *docs) List(ctx context.Context, dropID, collection string, q store.DocQuery) (store.DocPage, error) {
	limit := clampLimit(q.Limit)
	orderBy := q.OrderBy
	if orderBy == "" {
		orderBy = "createdAt"
	}
	args := []any{dropID, collection}
	conds := []string{"drop_id = $1", "collection = $2"}
	for _, c := range q.Where {
		sql, err := condition(c, &args)
		if err != nil {
			return store.DocPage{}, fmt.Errorf("%w: %v", store.ErrInvalidCursor, err)
		}
		conds = append(conds, sql)
	}
	dir, cmp := "ASC", ">"
	if q.Desc {
		dir, cmp = "DESC", "<"
	}
	var sortExpr string
	if col, ok := columnOf[orderBy]; ok {
		sortExpr = col
	} else {
		args = append(args, orderBy)
		sortExpr = fieldKey(dataField(len(args)))
	}
	hash := queryHash(q)
	if q.After != "" {
		cur, err := decodeDocCursor(q.After, hash)
		if err != nil {
			return store.DocPage{}, err
		}
		if docfilter.IsColumn(orderBy) {
			a, err := columnArg(orderBy, cur.V)
			if err != nil {
				return store.DocPage{}, fmt.Errorf("%w: bad sort value", store.ErrInvalidCursor)
			}
			args = append(args, a, cur.ID)
			conds = append(conds, fmt.Sprintf("(%s, id) %s ($%d, $%d)", sortExpr, cmp, len(args)-1, len(args)))
		} else {
			args = append(args, string(cur.V), cur.ID)
			conds = append(conds, fmt.Sprintf("(%s, id) %s (%s, $%d)", sortExpr, cmp, fieldKey(fmt.Sprintf("$%d::jsonb", len(args)-1)), len(args)))
		}
	}
	args = append(args, limit+1)
	rows, err := r.db.q.QueryContext(ctx, `SELECT `+docCols+` FROM docs WHERE `+strings.Join(conds, " AND ")+
		fmt.Sprintf(` ORDER BY %s %s, id %s LIMIT $%d`, sortExpr, dir, dir, len(args)), args...)
	if err != nil {
		return store.DocPage{}, err
	}
	defer func() { _ = rows.Close() }()
	var items []store.Doc
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return store.DocPage{}, err
		}
		items = append(items, *d)
	}
	if err := rows.Err(); err != nil {
		return store.DocPage{}, err
	}
	page := store.DocPage{Items: items}
	if len(items) > limit {
		last := items[limit-1]
		page.Items = items[:limit]
		page.Next = encodeDocCursor(docCursor{V: sortValue(&last, orderBy), ID: last.ID, H: hash})
	}
	return page, nil
}
