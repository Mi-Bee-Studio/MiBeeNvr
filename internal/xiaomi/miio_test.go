// SPDX-License-Identifier: MIT

package xiaomi

import (
	"encoding/hex"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMIIOPacketRoundTrip(t *testing.T) {
	t.Helper()
	token := []byte("0123456789abcdef")
	want := []byte(`{"id":1,"method":"set_motor","params":[{"operation":1}]}`)
	packet, err := BuildMIIOPacket(0x11223344, 0x55667788, want, token)
	require.NoError(t, err)
	require.Equal(t, uint16(miIOMagic), uint16(packet[0])<<8|uint16(packet[1]))
	require.Equal(t, len(packet), int(packet[2])<<8|int(packet[3]))

	devID, stamp, got, err := ParseMIIOPacket(packet, token)
	require.NoError(t, err)
	require.Equal(t, uint32(0x11223344), devID)
	require.Equal(t, uint32(0x55667788), stamp)
	require.Equal(t, want, got)

	packet[len(packet)-1] ^= 0xFF
	_, _, _, err = ParseMIIOPacket(packet, token)
	require.ErrorContains(t, err, "checksum")
}

func TestMIIOClientHelloAndSetMotor(t *testing.T) {
	t.Helper()
	token := []byte("0123456789abcdef")
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer pc.Close()

	var gotMotor string
	var motorMu sync.Mutex
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for i := 0; i < 2; i++ {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			pkt := buf[:n]
			if string(pkt) == string(mustHex(t, miIOHelloPacket)) {
				resp, err := BuildMIIOPacket(42, 1, []byte(`{"id":0,"result":[{"token":"`+hex.EncodeToString(token)+`"}]}`), token)
				if err != nil {
					return
				}
				_, _ = pc.WriteTo(resp, addr)
				continue
			}
			_, _, plain, err := ParseMIIOPacket(pkt, token)
			if err == nil {
				motorMu.Lock()
				gotMotor = string(plain)
				motorMu.Unlock()
			}
			resp, _ := BuildMIIOPacket(42, 2, []byte(`{"id":1,"result":["ok"]}`), token)
			_, _ = pc.WriteTo(resp, addr)
		}
	}()

	c, err := DialMIIOAddr(pc.LocalAddr().String(), hex.EncodeToString(token), 2*time.Second)
	require.NoError(t, err)
	defer c.Close()
	require.NoError(t, c.SetMotor(1))
	motorMu.Lock()
	defer motorMu.Unlock()
	require.Contains(t, gotMotor, `"method":"set_motor"`)
	require.Contains(t, gotMotor, `"operation":1`)
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}
