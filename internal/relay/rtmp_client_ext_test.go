package relay

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"github.com/bluenviron/gortmplib/pkg/bytecounter"
	"github.com/stretchr/testify/require"
)

// captureConn records every byte written so the raw RTMP chunk header can be
// asserted without a live receiver.
type captureConn struct {
	bytes.Buffer
}

func (c *captureConn) Read(_ []byte) (int, error)        { return 0, io.EOF }
func (c *captureConn) Close() error                      { return nil }
func (c *captureConn) LocalAddr() net.Addr               { return nil }
func (c *captureConn) RemoteAddr() net.Addr              { return nil }
func (c *captureConn) SetDeadline(_ time.Time) error     { return nil }
func (c *captureConn) SetReadDeadline(_ time.Time) error { return nil }
func (c *captureConn) SetWriteDeadline(_ time.Time) error {
	return nil
}

var _ net.Conn = (*captureConn)(nil)

// TestWriteRawMessageExtendedTimestamp covers the RTMP 24-bit timestamp
// ceiling: a relay target running longer than 4h39m must switch the chunk
// header to the 0xFFFFFF sentinel and carry the real 32-bit timestamp in the
// extended field. Truncating instead makes every receiver see a huge backward
// jump at that mark.
func TestWriteRawMessageExtendedTimestamp(t *testing.T) {
	conn := &captureConn{}
	c := &rtmpPublishConn{
		nconn:     conn,
		bc:        bytecounter.NewReadWriter(conn),
		chunkSize: 4,
		streamID:  0x1000000,
	}
	const ts = uint32(0x01000000) // 4h39m37s
	payload := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	require.NoError(t, c.writeRawMessage(6, 0x09, ts, payload))

	data := conn.Bytes()
	// First chunk: 12-byte type-0 header + 4-byte extended timestamp + 4 body.
	require.GreaterOrEqual(t, len(data), 12+4+4)
	require.Equal(t, byte(6), data[0])
	require.Equal(t, []byte{0xFF, 0xFF, 0xFF}, data[1:4], "24-bit field must be the sentinel")
	require.Equal(t, uint32(len(payload)), uint32(data[4])<<16|uint32(data[5])<<8|uint32(data[6]))
	require.Equal(t, byte(0x09), data[7])
	require.Equal(t, ts, binary.BigEndian.Uint32(data[12:16]), "extended timestamp goes after the type-0 header")
	require.Equal(t, payload[:4], data[16:20])

	// Continuation chunks: 1-byte type-3 header + extended timestamp + payload.
	data = data[20:]
	require.Equal(t, byte(0xC0|6), data[0])
	require.Equal(t, ts, binary.BigEndian.Uint32(data[1:5]))
	require.Equal(t, payload[4:8], data[5:9])
	data = data[9:]
	require.Equal(t, byte(0xC0|6), data[0])
	require.Equal(t, ts, binary.BigEndian.Uint32(data[1:5]))
	require.Equal(t, payload[8:], data[5:7])
	require.Len(t, data, 7)
}

// TestWriteRawMessageBelowExtendedTimestamp pins the unchanged path for the
// normal case (no extended field, no extra bytes).
func TestWriteRawMessageBelowExtendedTimestamp(t *testing.T) {
	conn := &captureConn{}
	c := &rtmpPublishConn{
		nconn:     conn,
		bc:        bytecounter.NewReadWriter(conn),
		chunkSize: 128,
		streamID:  0x1000000,
	}
	const ts = uint32(0x00FFFFFE)
	payload := []byte{0xAA, 0xBB}
	require.NoError(t, c.writeRawMessage(6, 0x09, ts, payload))

	data := conn.Bytes()
	require.Len(t, data, 12+len(payload))
	require.Equal(t, []byte{0xFF, 0xFF, 0xFE}, data[1:4])
	require.Equal(t, payload, data[12:])
}
