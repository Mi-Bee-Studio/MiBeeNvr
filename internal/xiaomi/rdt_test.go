// SPDX-License-Identifier: MIT
//
// CS2 channel-1 RDT (SD card file list / event types) and MISS 0x10D playback
// parity tests, based on documented community protocol specs
// (genosajd/xiaomi-pc-view MIT, MiEcosystem/miot-plugin-sdk public API names).

package xiaomi

import (
	"encoding/binary"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseSDFiles(t *testing.T) {
	t.Helper()
	buf := make([]byte, 24)
	binary.LittleEndian.PutUint32(buf[0:], 1700000000)
	buf[4] = 0 // duration 0 => 60s
	buf[5] = 1 // motion
	buf[6] = 1 // saved
	binary.LittleEndian.PutUint32(buf[8:], 1700000060)
	buf[12] = 42
	buf[13] = 0
	buf[14] = 0
	buf[15] = 1 // being deleted: skip
	binary.LittleEndian.PutUint32(buf[16:], 1699999940)
	buf[20] = 30

	got := parseSDFiles(buf)
	require.Len(t, got, 2)
	require.Equal(t, int64(1699999940), got[0].Start)
	require.Equal(t, int64(30), got[0].Duration)
	require.Equal(t, int64(1700000000), got[1].Start)
	require.Equal(t, int64(60), got[1].Duration)
	require.True(t, got[1].Motion)
	require.True(t, got[1].Saved)
}

func TestParseSDEvents(t *testing.T) {
	t.Helper()
	page := make([]byte, 44+64)
	binary.LittleEndian.PutUint32(page[4:], 1) // last page index
	binary.LittleEndian.PutUint32(page[8:], 0) // page index
	binary.LittleEndian.PutUint64(page[44:], 1700000000)
	binary.LittleEndian.PutUint32(page[52:], 8) // AI
	binary.LittleEndian.PutUint64(page[76:], 1700000060)
	binary.LittleEndian.PutUint32(page[84:], 1) // people motion
	events, last := parseSDEvents(page)
	require.False(t, last)
	require.Len(t, events, 2)
	require.Equal(t, SDEvent{Start: 1700000000, Type: 8}, events[0])

	lastPage := make([]byte, 44+32)
	binary.LittleEndian.PutUint32(lastPage[4:], 1)
	binary.LittleEndian.PutUint32(lastPage[8:], 1)
	binary.LittleEndian.PutUint64(lastPage[44:], 1700000120)
	binary.LittleEndian.PutUint32(lastPage[52:], 19)
	events2, last := parseSDEvents(lastPage)
	require.True(t, last)
	merged := mergeSDEvents(append(events, events2...))
	require.Len(t, merged, 3)
	require.Equal(t, 19, merged[2].Type)
}

// mockRDTConn implements both MISSConn and the RDT channel for hermetic tests.
type mockRDTConn struct {
	*mockMISSConn
	rdtIn  chan []byte
	rdtOut [][]byte
	mu     sync.Mutex
	key    []byte
}

func newMockRDTConn(key []byte) *mockRDTConn {
	return &mockRDTConn{mockMISSConn: &mockMISSConn{}, rdtIn: make(chan []byte, 32), key: key}
}

func (m *mockRDTConn) ReadRDT() ([]byte, error) {
	msg, ok := <-m.rdtIn
	if !ok {
		return nil, net.ErrClosed
	}
	return msg, nil
}

func (m *mockRDTConn) WriteRDT(data []byte) error {
	plain, err := Decode(data, m.key)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.rdtOut = append(m.rdtOut, plain)
	m.mu.Unlock()
	return nil
}

func (m *mockRDTConn) pushResponse(cmd uint32, payload []byte) {
	size := 12 + len(payload)
	msg := make([]byte, size)
	binary.LittleEndian.PutUint32(msg[0:], cmd)
	binary.LittleEndian.PutUint32(msg[4:], uint32(len(payload)))
	binary.LittleEndian.PutUint32(msg[8:], 0) // status
	copy(msg[12:], payload)
	enc, err := Encode(msg, m.key)
	if err != nil {
		panic(err)
	}
	m.rdtIn <- enc
}

func TestSDFilesAndEventsRDTRequest(t *testing.T) {
	t.Helper()
	key := make([]byte, 32)
	mock := newMockRDTConn(key)
	client := NewTestMISSClient(mock)
	client.key = key
	client.startRDTLoop()

	go func() {
		// Wait for the file-list request before answering.
		for {
			mock.mu.Lock()
			n := len(mock.rdtOut)
			mock.mu.Unlock()
			if n > 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		body := make([]byte, 8)
		binary.LittleEndian.PutUint32(body[0:], 1700000000)
		body[5] = 1
		mock.pushResponse(rdtFileList, body)
	}()

	files, err := client.SDFiles(2 * time.Second)
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, int64(1700000000), files[0].Start)

	// Event list with paging.
	go func() {
		p1 := make([]byte, 44+32)
		binary.LittleEndian.PutUint32(p1[4:], 1)
		binary.LittleEndian.PutUint64(p1[44:], 1700000000)
		binary.LittleEndian.PutUint32(p1[52:], 8)
		mock.pushResponse(rdtEventTypes, p1)
		p2 := make([]byte, 44+32)
		binary.LittleEndian.PutUint32(p2[4:], 1)
		binary.LittleEndian.PutUint32(p2[8:], 1)
		binary.LittleEndian.PutUint64(p2[44:], 1700000060)
		binary.LittleEndian.PutUint32(p2[52:], 1)
		mock.pushResponse(rdtEventTypes, p2)
	}()
	events, err := client.SDEvents("20261114", 2*time.Second)
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.Equal(t, 8, events[0].Type)
}

func TestStartPlaybackRequestAndResponse(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	resp := []byte(`{"id":1700000000,"status":"ok","starttime":1700000000,"duration":60}`)
	enc, err := Encode(append(binary.BigEndian.AppendUint32(nil, missCmdPlaybackRes), resp...), client.key)
	require.NoError(t, err)
	mock.readCmdResp = struct {
		cmd  uint32
		data []byte
	}{cmd: missCmdEncoded, data: enc}

	got, err := client.StartPlayback(1700000000, 4, "0", 2*time.Second)
	require.NoError(t, err)
	require.Equal(t, "ok", got.Status)
	require.Equal(t, int64(60), got.Duration)

	_, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	require.Equal(t, uint32(missCmdPlaybackReq), binary.BigEndian.Uint32(decoded))
	var params map[string]any
	require.NoError(t, json.Unmarshal(decoded[4:], &params))
	require.Equal(t, float64(1700000000), params["sessionid"])
	require.Equal(t, float64(4), params["speed"])
	require.Equal(t, "0", params["channel"])
}
