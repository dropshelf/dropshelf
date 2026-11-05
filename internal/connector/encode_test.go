package connector

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTheEncoderWritesOnlyJSON(t *testing.T) {
	e := newEncoder(1 << 20)
	require.NoError(t, e.Columns([]Column{{Name: "x", Type: TypeNumber}}))
	for _, f := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 1.5} {
		require.NoError(t, e.Row([]any{f}))
	}
	body := e.body()
	require.True(t, json.Valid(body), string(body))
	require.JSONEq(t, `{"columns":[{"name":"x","type":"number"}],"rows":[["NaN"],["+Inf"],["-Inf"],[1.5]]}`, string(body))

	before := newEncoder(1 << 20)
	require.Error(t, before.Row([]any{1}), "a row before the columns is a driver bug")
}
