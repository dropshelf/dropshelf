package mcpkind

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"

	"github.com/dropshelf/dropshelf/internal/connector"
	filler "github.com/dropshelf/dropshelf/internal/connector/fill"
)

// MaxArgsBytes is the most a call's args may take, encoded.
const MaxArgsBytes = filler.MaxBytes

// MaxFilledBytes is the most a call's args may take once its placeholders are filled.
const MaxFilledBytes = filler.MaxFilledBytes

// Uses is what a call's args do with their placeholders.
type Uses = filler.Uses

// Scan holds the placeholders of a call's args to its declared parameters.
func Scan(args json.RawMessage, params []connector.Param) (Uses, error) {
	return filler.Scan(args, params, "args")
}

// Fill replaces the placeholders of a call's args with their values.
func Fill(args json.RawMessage, params []connector.Param, values map[string]any) (json.RawMessage, error) {
	return filler.Fill(args, params, values, "args")
}

// Hash keys a call's approval and a member's consent: the source, the tool, the args in canonical
// form and the declared parameters, each length-prefixed so no two inputs share a boundary.
func Hash(sourceID, tool string, args json.RawMessage, params []connector.Param) string {
	canon := args
	if root, err := filler.Decode(args, "args"); err == nil {
		if b, err := json.Marshal(root); err == nil {
			canon = b
		}
	}
	sorted := append([]connector.Param(nil), params...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	ps, _ := json.Marshal(sorted)
	h := sha256.New()
	for _, part := range [][]byte{[]byte("mcp"), []byte(sourceID), []byte(tool), canon, ps} {
		h.Write([]byte(strconv.Itoa(len(part)) + ":"))
		h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))
}
