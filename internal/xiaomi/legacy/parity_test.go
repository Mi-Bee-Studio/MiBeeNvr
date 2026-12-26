// SPDX-License-Identifier: MIT

package legacy

import (
	"encoding/binary"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/tutk"
	"github.com/stretchr/testify/require"
)

func TestLegacyDecodePayloadAqaraG2H264(t *testing.T) {
	t.Helper()
	// Aqara G2 H264 must use DecodeVideo, not generic ChaCha20 Decode
	// (go2rtc 0365d22, #2620). Annex-B payload passes DecodeVideo untouched.
	annexB := []byte{0, 0, 0, 1, 0x65, 0xaa, 0xbb}
	got, err := decodePayload(ModelAqaraG2, tutk.CodecH264, annexB, make([]byte, 32))
	require.NoError(t, err)
	require.Equal(t, annexB, got)
}

func TestLegacyDecodeVideoUint64Bounds(t *testing.T) {
	t.Helper()
	data := make([]byte, 40)
	data[8] = 1
	binary.LittleEndian.PutUint32(data[9:], 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(data[13:], 0xFFFFFFFF)
	_, err := DecodeVideo(data, make([]byte, 32))
	require.Error(t, err)
}
