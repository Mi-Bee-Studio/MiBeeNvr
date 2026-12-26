// SPDX-License-Identifier: MIT
//
// Xiaomi cloud vendor mapping and regional API endpoint parity with
// go2rtc v1.11.0.

package xiaomi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestXiaomiVendorName(t *testing.T) {
	t.Helper()
	for _, tc := range []struct {
		id   byte
		want string
	}{
		{1, "tutk"},
		{3, "agora"},
		{4, "cs2"},
		{6, "mtp"},
		{0, "0"},
		{7, "7"},
	} {
		require.Equal(t, tc.want, xiaomiVendorName(tc.id), "vendor id %d", tc.id)
	}
}

func TestXiaomiVendorSupported(t *testing.T) {
	t.Helper()
	for _, tc := range []struct {
		vendor string
		want   bool
	}{
		{"cs2", true},
		{"tutk", true},
		{"mtp", false},
		{"agora", false},
		{"unknown", false},
	} {
		require.Equal(t, tc.want, xiaomiVendorSupported(tc.vendor), tc.vendor)
	}
}

func TestGetAPIBaseURLRegions(t *testing.T) {
	t.Helper()
	require.Equal(t, "https://api.io.mi.com/app", getAPIBaseURL("cn"))
	require.Equal(t, "https://in.api.io.mi.com/app", getAPIBaseURL("in"))
	require.Equal(t, "https://tw.api.io.mi.com/app", getAPIBaseURL("tw"))
	require.Equal(t, "https://de.api.io.mi.com/app", getAPIBaseURL("de"))
}
