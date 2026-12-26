// SPDX-License-Identifier: MIT

package xiaomi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestXiaomiControlPropWhitelist(t *testing.T) {
	t.Helper()
	prop, ok := XiaomiControlProp("spotlight", "isa.camera.700sa")
	require.True(t, ok)
	require.Equal(t, xiaomiMIoTProp{SIID: 6, PIID: 16}, prop)
	_, ok = XiaomiControlProp("spotlight", "chuangmi.camera.046c04")
	require.False(t, ok, "unlisted model must not accept arbitrary property writes")
	_, ok = XiaomiControlProp("delete_camera", "isa.camera.700sa")
	require.False(t, ok)

	require.Error(t, SetXiaomiControl(XiaomiCloudConfig{}, "did", "isa.camera.700sa", "spotlight", true),
		"unsupported control or missing cloud credentials must fail")
}
