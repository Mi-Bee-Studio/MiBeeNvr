// SPDX-License-Identifier: MIT
//
// go2rtc v1.11.0 model/transport parity regressions.

package xiaomi

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMISSStartMediaSubDID(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	client.subdid = "battery-cam-did"

	require.NoError(t, client.StartMedia("", "", true))
	cmd, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	require.Equal(t, uint32(missCmdEncoded), cmd)
	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	require.Equal(t, uint32(missCmdVideoStart), binary.BigEndian.Uint32(decoded))
	require.Equal(t, `{"enableaudio":1,"subdid":"battery-cam-did"}`, string(decoded[4:]))

	require.NoError(t, client.StopMedia())
	_, data, ok = mock.lastWrittenCmd()
	require.True(t, ok)
	decoded, err = Decode(data, client.key)
	require.NoError(t, err)
	require.Equal(t, uint32(missCmdVideoStop), binary.BigEndian.Uint32(decoded))
	require.Equal(t, `{"videoquality":0,"enableaudio":0,"subdid":"battery-cam-did"}`, string(decoded[4:]))
}

func TestMISSStartMediaC300v2Quality3(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	client.model = ModelC300v2
	require.NoError(t, client.StartMedia("", "", false))

	_, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	require.Contains(t, string(decoded[4:]), `"videoquality":3`)
}

func TestMISSReadPacketYunluP50TimestampMicroseconds(t *testing.T) {
	t.Helper()
	hdr := make([]byte, missHdrSize)
	binary.LittleEndian.PutUint32(hdr[4:], missCodecH264)
	binary.LittleEndian.PutUint64(hdr[16:], 1234567890) // microseconds
	key := make([]byte, 32)
	encPayload, err := Encode([]byte{0x00, 0x00, 0x00, 0x01, 0x65}, key)
	require.NoError(t, err)
	client := NewTestMISSClient(&mockMISSConnReadPacket{hdr: hdr, payload: encPayload})
	client.key = key
	client.model = ModelYunluP50

	pkt, err := client.ReadPacket()
	require.NoError(t, err)
	require.Equal(t, uint64(1234567), pkt.Timestamp)
}
