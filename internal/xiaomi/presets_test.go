// SPDX-License-Identifier: MIT

package xiaomi

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseXiaomiPresetValue(t *testing.T) {
	t.Helper()
	name := base64.StdEncoding.EncodeToString([]byte("_front door_"))
	encoded, _ := json.Marshal([]map[string]any{
		{"idx": 1, "location": `{"x":637,"y":63,"scale":10}`, "name": name},
		{"idx": 2, "location": `{"x":100,"y":50,"scale":10}`, "name": "Hall"},
	})
	got := parseXiaomiPresetValue(string(encoded))
	require.Len(t, got, 2)
	require.Equal(t, "1", got[0].Token)
	require.Equal(t, "_front door_", got[0].Name)
	require.Contains(t, got[0].Location, "637")
	require.Equal(t, "Hall", got[1].Name)

	cw := []any{map[string]any{"idx": float64(3), "location": float64(42), "pos": []any{637, 63}, "scale": float64(10), "name": "Gate"}}
	gotCW := parseXiaomiPresetValue(cw)
	require.Len(t, gotCW, 1)
	require.Equal(t, "3", gotCW[0].Token)
	require.Equal(t, "42", gotCW[0].Location)
	require.Equal(t, "Gate", gotCW[0].Name)
	require.Empty(t, parseXiaomiPresetValue("not json"))
}

func TestXiaomiPresetPropSetsOrder(t *testing.T) {
	t.Helper()
	sets := xiaomiPresetPropSets("isa.camera.700sa")
	require.Equal(t, 9, sets[0].ListSIID)
	require.Equal(t, 6, sets[0].PositionSIID)
	sets = xiaomiPresetPropSets("chuangmi.camera.079ac1")
	require.Equal(t, 10, sets[0].ListSIID)
}

func TestMIoTPropParams(t *testing.T) {
	t.Helper()
	require.JSONEq(t, `{"params":[{"did":"d1","siid":10,"piid":1}]}`, buildMIoTPropGetParams("d1", 10, 1))
	require.JSONEq(t, `{"params":[{"did":"d1","siid":10,"piid":2,"value":"loc"}]}`, buildMIoTPropSetParams("d1", 10, 2, "loc"))
}
