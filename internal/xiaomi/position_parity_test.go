// SPDX-License-Identifier: MIT
//
// Xiaomi PTZ position feedback over MISS 0x112 {"operation":6} / 0x113.

package xiaomi

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMISSClientReadCommandNormalizesAndBroadcasts(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	inner := append(binary.BigEndian.AppendUint32(nil, missCmdMotorRes),
		append([]byte(`{"ret":0,"angle":56.63,"elevation":23.09}`), 0)...)
	enc, err := Encode(inner, client.key)
	require.NoError(t, err)
	mock.readCmdResp = struct {
		cmd  uint32
		data []byte
	}{cmd: missCmdEncoded, data: enc}

	sub := client.SubscribeCommands()
	defer client.UnsubscribeCommands(sub)

	cmd, data, err := client.readCommand()
	require.NoError(t, err)
	require.Equal(t, uint32(missCmdMotorRes), cmd)
	require.Equal(t, `{"ret":0,"angle":56.63,"elevation":23.09}`, string(data))

	select {
	case got := <-sub:
		require.Equal(t, uint32(missCmdMotorRes), got.Cmd)
		require.Equal(t, `{"ret":0,"angle":56.63,"elevation":23.09}`, string(got.Data))
	case <-time.After(time.Second):
		t.Fatal("subscriber did not receive 0x113 response")
	}
}

func TestMISSGetPositionOperation6(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	inner := append(binary.BigEndian.AppendUint32(nil, missCmdMotorRes),
		append([]byte(`{"ret":0,"angle":56.63,"elevation":23.09}`), 0)...)
	enc, err := Encode(inner, client.key)
	require.NoError(t, err)
	mock.readCmdResp = struct {
		cmd  uint32
		data []byte
	}{cmd: missCmdEncoded, data: enc}

	pos, err := client.GetPosition()
	require.NoError(t, err)
	require.InDelta(t, 56.63, pos.Pan, 0.01)
	require.InDelta(t, 23.09, pos.Tilt, 0.01)

	cmd, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	require.Equal(t, uint32(missCmdEncoded), cmd)
	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	require.Equal(t, uint32(missCmdMotorReq), binary.BigEndian.Uint32(decoded))
	require.Equal(t, `{"operation":6}`, string(decoded[4:]))
}

func TestMISSGetPositionCWCoords(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	inner := binary.BigEndian.AppendUint32(nil, missCmdMotorRes)
	inner = append(inner, []byte(`{"ret":0,"x":637,"y":63,"scale":10}`)...)
	enc, err := Encode(inner, client.key)
	require.NoError(t, err)
	mock.readCmdResp = struct {
		cmd  uint32
		data []byte
	}{cmd: missCmdEncoded, data: enc}

	pos, err := client.GetPosition()
	require.NoError(t, err)
	require.Equal(t, 637, pos.X)
	require.Equal(t, 63, pos.Y)
	require.Equal(t, 10, pos.Scale)
}
