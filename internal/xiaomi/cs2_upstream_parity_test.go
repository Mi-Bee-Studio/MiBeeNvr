// SPDX-License-Identifier: MIT
//
// CS2 upstream-v1.11.0 parity regressions (Close frame, channel bounds,
// UDP handshake retransmit and IPv4 address normalization).

package xiaomi

import (
	"encoding/binary"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// recordingCS2Conn records writes and whether Close was called.
type recordingCS2Conn struct {
	writes [][]byte
	closed bool
	err    error
}

func (m *recordingCS2Conn) Read([]byte) (int, error) { return 0, m.err }
func (m *recordingCS2Conn) Write(b []byte) (int, error) {
	buf := make([]byte, len(b))
	copy(buf, b)
	m.writes = append(m.writes, buf)
	return len(b), nil
}
func (m *recordingCS2Conn) Close() error                     { m.closed = true; return nil }
func (m *recordingCS2Conn) LocalAddr() net.Addr              { return mockAddr{} }
func (m *recordingCS2Conn) RemoteAddr() net.Addr             { return mockAddr{} }
func (m *recordingCS2Conn) SetDeadline(time.Time) error      { return nil }
func (m *recordingCS2Conn) SetReadDeadline(time.Time) error  { return nil }
func (m *recordingCS2Conn) SetWriteDeadline(time.Time) error { return nil }

// TestCS2ConnCloseSendsCloseFrame pins the upstream 41ce11e fix: tell the
// camera to release its limited P2P streaming slot before closing the socket.
func TestCS2ConnCloseSendsCloseFrame(t *testing.T) {
	t.Helper()
	mock := &recordingCS2Conn{err: net.ErrClosed}
	c := &CS2Conn{
		Conn:     mock,
		isTCP:    false,
		channels: [4]*cs2DataChannel{newCS2DataChannel(0, 10), nil, newCS2DataChannel(250, 100), nil},
	}

	require.NoError(t, c.Close())
	require.True(t, mock.closed, "underlying connection must be closed")
	require.Len(t, mock.writes, 1, "must send exactly one close frame")
	require.Equal(t, []byte{cs2Magic, cs2MsgClose, 0, 0}, mock.writes[0])
}

func cs2TestDRWFrame(ch byte, seq uint16, payload []byte) []byte {
	n := 4 + len(payload)
	frame := make([]byte, 8+n)
	frame[0] = cs2Magic
	frame[1] = cs2MsgDrw
	binary.BigEndian.PutUint16(frame[2:], uint16(n+4))
	frame[4] = cs2MagicDrw
	frame[5] = ch
	binary.BigEndian.PutUint16(frame[6:], seq)
	copy(frame[8:], payload)
	return frame
}

func cs2TestCommandFrame(cmd uint32, payload []byte) []byte {
	// Channel 0 DRW frame: 4-byte BE payload length prefix + command.
	body := make([]byte, 4+4+len(payload))
	binary.BigEndian.PutUint32(body, uint32(4+len(payload)))
	binary.BigEndian.PutUint32(body[4:], cmd)
	copy(body[8:], payload)
	return cs2TestDRWFrame(0, 1, body)
}

// TestCS2WorkerUnknownChannelAndSharedAudioChannel pins the upstream
// 779f449/25f1b1b and 5b60766 fixes: an out-of-range channel must never panic
// or disconnect the worker, UDP must still ACK unknown channels, and channel 3
// (hub battery camera audio) must share the channel-2 media queue.
func TestCS2WorkerUnknownChannelAndSharedAudioChannel(t *testing.T) {
	t.Helper()
	media := newCS2DataChannel(250, 100)
	audio := newCS2DataChannel(250, -1)
	audio.popBuf = media.popBuf

	payload := make([]byte, 4+len("hub-audio"))
	binary.BigEndian.PutUint32(payload, uint32(len("hub-audio")))
	copy(payload[4:], []byte("hub-audio"))

	mock := &mockCS2Conn{
		reads: [][]byte{
			cs2TestDRWFrame(9, 1, []byte{0, 0, 0, 4, 1, 2, 3, 4}), // out of range
			cs2TestDRWFrame(3, 0, payload),                        // channel 3
		},
		err: net.ErrClosed,
	}
	c := &CS2Conn{
		Conn:        mock,
		isTCP:       false,
		idleTimeout: time.Minute,
		channels:    [4]*cs2DataChannel{newCS2DataChannel(0, 10), nil, media, audio},
	}

	done := make(chan struct{})
	go func() { c.worker(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not exit")
	}

	require.NotContains(t, c.Error().Error(), "panic", "unknown channel must not panic")
	var acks int
	for _, w := range mock.writes {
		if len(w) >= 10 && w[0] == cs2Magic && w[1] == cs2MsgDrwAck {
			acks++
		}
	}
	require.Equal(t, 2, acks, "UDP must ACK even unknown channels")
	got, ok := media.Pop(20 * time.Millisecond)
	require.True(t, ok, "channel-3 audio must land in the shared media queue")
	require.Equal(t, []byte("hub-audio"), got)
}

func TestCS2ReadCommandNormalizesEncodedCommandEndianness(t *testing.T) {
	t.Helper()
	for _, tc := range []struct {
		name string
		cmd  uint32
		want uint32
	}{
		{"big-endian 0x1001", 0x1001, 0x1001},
		{"little-endian 0x1001", 0x01100000, 0x1001},
		{"plain 0x113", 0x113, 0x113},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := newCS2DataChannel(0, 10)
			payload := []byte(`{"ret":0,"angle":50}`)
			body := make([]byte, 4+4+len(payload))
			binary.BigEndian.PutUint32(body, uint32(4+len(payload)))
			if tc.cmd == 0x01100000 {
				binary.LittleEndian.PutUint32(body[4:], 0x1001)
			} else {
				binary.BigEndian.PutUint32(body[4:], tc.cmd)
			}
			copy(body[8:], payload)
			require.NoError(t, ch.Push(body))
			c := &CS2Conn{channels: [4]*cs2DataChannel{ch, nil, nil, nil}}

			cmd, data, err := c.ReadCommand()
			require.NoError(t, err)
			require.Equal(t, tc.want, cmd)
			require.Equal(t, `{"ret":0,"angle":50}`, string(data))
		})
	}
}

func TestCS2RetransmitLoopIgnoresWriteErrors(t *testing.T) {
	t.Helper()
	var attempts atomic.Int32
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		cs2RetransmitLoop(func([]byte) error {
			if attempts.Add(1) == 1 {
				return net.ErrClosed // transient sendto failure (e.g. ARP unresolved)
			}
			close(stop)
			return nil
		}, []byte{cs2Magic, cs2MsgLanSearch, 0, 0}, time.Millisecond, stop)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("retransmit loop stopped on first write error")
	}
	require.GreaterOrEqual(t, attempts.Load(), int32(2))
}

// TestCS2UDPHandshakeIPNormalizationAndRetransmit verifies that a 16-byte
// net.ParseIP address matches a 4-byte IPv4 UDP source (IP.Equal), and that
// the handshake keeps retransmitting after an initial lost probe.
func TestCS2UDPHandshakeIPNormalizationAndRetransmit(t *testing.T) {
	t.Helper()
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	require.NoError(t, err)
	defer server.Close()

	gotPackets := make(chan int, 4)
	go func() {
		buf := make([]byte, 1200)
		for i := 1; i <= 2; i++ {
			n, addr, err := server.ReadFromUDP(buf)
			if err != nil {
				return
			}
			gotPackets <- i
			if i == 2 {
				// 16-byte response with the same channel-0 echo.
				_, _ = server.WriteToUDP(buf[:n], addr)
			}
		}
	}()

	client, err := net.ListenUDP("udp4", nil)
	require.NoError(t, err)
	defer client.Close()
	require.NoError(t, client.SetDeadline(time.Now().Add(3*time.Second)))

	c := &cs2UDPConn{
		UDPConn: client,
		addr:    &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: server.LocalAddr().(*net.UDPAddr).Port},
	}
	req := make([]byte, 32)
	req[0], req[1] = cs2Magic, cs2MsgLanSearch
	res, err := c.WriteUntil(req, func(res []byte) bool { return len(res) >= 16 })
	require.NoError(t, err, "WriteUntil must accept 4-byte IPv4 source and retransmit")
	require.Equal(t, req, res)
	require.Equal(t, 1, <-gotPackets)
	require.Equal(t, 2, <-gotPackets)
}

func TestCS2NewUDPConnIPv4Normalization(t *testing.T) {
	t.Helper()
	c, err := cs2NewUDPConn("127.0.0.1", 32108)
	require.NoError(t, err)
	defer c.Close()
	u := c.(*cs2UDPConn)
	require.Len(t, u.addr.IP, 4, "IPv4 destination must be normalized to 4 bytes")
	require.NotNil(t, u.UDPConn.LocalAddr().(*net.UDPAddr).IP.To4(), "socket must be IPv4")
}

func TestCS2RDTChannelWriteAndRead(t *testing.T) {
	t.Helper()
	media := newCS2DataChannel(250, 100)
	audio := newCS2DataChannel(250, -1)
	audio.popBuf = media.popBuf
	rdt := newCS2DataChannel(0, 64)
	mock := &recordingCS2Conn{err: net.ErrClosed}
	c := &CS2Conn{
		Conn:     mock,
		isTCP:    false,
		channels: [4]*cs2DataChannel{newCS2DataChannel(0, 10), rdt, media, audio},
	}

	// Inbound RDT frame on channel 1 must be queued (2-byte length prefix + payload).
	payload := make([]byte, 4+5)
	binary.BigEndian.PutUint32(payload, 5)
	copy(payload[4:], []byte("files"))
	mockRead := &mockCS2Conn{
		reads: [][]byte{cs2TestDRWFrame(1, 0, payload)},
		err:   net.ErrClosed,
	}
	c.Conn = mockRead
	done := make(chan struct{})
	go func() { c.worker(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not exit")
	}
	got, err := c.ReadRDT()
	require.NoError(t, err)
	require.Equal(t, []byte("files"), got)

	// Outbound RDT frame must carry channel 1 and the exact payload.
	c.Conn = mock
	require.NoError(t, c.WriteRDT([]byte{0xDE, 0xAD, 0xBE, 0xEF}))
	require.Len(t, mock.writes, 1)
	w := mock.writes[0]
	require.Equal(t, byte(cs2Magic), w[0])
	require.Equal(t, byte(cs2MsgDrw), w[1])
	require.Equal(t, byte(cs2MagicDrw), w[4])
	require.Equal(t, byte(1), w[5])
	require.Equal(t, uint32(4), binary.BigEndian.Uint32(w[8:]))
	require.Equal(t, []byte{0xDE, 0xAD, 0xBE, 0xEF}, w[12:])
}
