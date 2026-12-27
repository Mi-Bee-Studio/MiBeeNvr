package peer

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// 2026-12-27：心跳扩展字段（更新标识先行握手）必须向后兼容，
// 老端不带 ext 时仍可正常 ping/pong。
func TestHeartbeatExtWireCompat(t *testing.T) {
	in := Ping{Timestamp: 123456, Ext: &HeartbeatExt{
		Rev: 3, UpdatePending: true, UpdateKind: "quota",
		BoundCount: 2, Quota: 4, BindingsDigest: "abcd1234",
	}}
	raw, err := Marshal(MessageTypePing, in)
	require.NoError(t, err)
	var msg Message
	require.NoError(t, json.Unmarshal(raw, &msg))
	var out Ping
	require.NoError(t, UnmarshalPayload(&msg, &out))
	require.NotNil(t, out.Ext)
	require.Equal(t, 3, out.Ext.Rev)
	require.True(t, out.Ext.UpdatePending)
	require.Equal(t, "quota", out.Ext.UpdateKind)
	require.Equal(t, 2, out.Ext.BoundCount)
	require.Equal(t, 4, out.Ext.Quota)
	require.Equal(t, "abcd1234", out.Ext.BindingsDigest)

	pong := Pong(in)
	require.Equal(t, in.Ext, pong.Ext)

	var legacy Message
	require.NoError(t, json.Unmarshal([]byte(`{"type":"ping","payload":{"timestamp":1}}`), &legacy))
	var legacyPing Ping
	require.NoError(t, UnmarshalPayload(&legacy, &legacyPing))
	require.Nil(t, legacyPing.Ext)
}
