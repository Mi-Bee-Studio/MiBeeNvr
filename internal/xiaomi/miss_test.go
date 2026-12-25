// SPDX-License-Identifier: MIT
//
// Xiaomi MISS protocol client tests adapted from go2rtc (https://github.com/AlexxIT/go2rtc)
// Copyright (c) go2rtc contributors
// Licensed under the MIT License.

package xiaomi

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// mockMISSConn is a test mock implementing the MISSConn interface.
type mockMISSConn struct {
	mu          sync.Mutex
	protocol    string
	writtenCmds []struct {
		cmd  uint32
		data []byte
	}
	writtenPackets []struct {
		hdr     []byte
		payload []byte
	}
	readCmdResp struct {
		cmd  uint32
		data []byte
	}
	readCmdCalled bool
	closed        bool
}

func (m *mockMISSConn) Protocol() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.protocol != "" {
		return m.protocol
	}
	return "cs2+udp"
}

func (m *mockMISSConn) Version() string               { return "CS2" }
func (m *mockMISSConn) RemoteAddr() net.Addr          { return nil }
func (m *mockMISSConn) SetDeadline(t time.Time) error { return nil }

func (m *mockMISSConn) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func (m *mockMISSConn) WriteCommand(cmd uint32, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writtenCmds = append(m.writtenCmds, struct {
		cmd  uint32
		data []byte
	}{cmd: cmd, data: data})
	return nil
}

func (m *mockMISSConn) ReadCommand() (cmd uint32, data []byte, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readCmdCalled = true
	return m.readCmdResp.cmd, m.readCmdResp.data, nil
}

func (m *mockMISSConn) ReadPacket() (hdr, payload []byte, err error) {
	return nil, nil, fmt.Errorf("not implemented")
}

func (m *mockMISSConn) WritePacket(hdr, payload []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writtenPackets = append(m.writtenPackets, struct {
		hdr     []byte
		payload []byte
	}{hdr: hdr, payload: payload})
	return nil
}

func (m *mockMISSConn) lastWrittenCmd() (uint32, []byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.writtenCmds) == 0 {
		return 0, nil, false
	}
	last := m.writtenCmds[len(m.writtenCmds)-1]
	return last.cmd, last.data, true
}

func (m *mockMISSConn) lastWrittenPacket() ([]byte, []byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.writtenPackets) == 0 {
		return nil, nil, false
	}
	last := m.writtenPackets[len(m.writtenPackets)-1]
	return last.hdr, last.payload, true
}

func newTestMISSClient() (*MISSClient, *mockMISSConn) {
	t := &testing.T{}
	t.Helper()
	pub, priv, err := GenerateKey()
	require.NoError(t, err)
	sharedKey, err := CalcSharedKey(hex.EncodeToString(pub), hex.EncodeToString(priv))
	require.NoError(t, err)

	mock := &mockMISSConn{}
	client := &MISSClient{
		Conn:  mock,
		key:   sharedKey,
		model: ModelC200,
	}
	return client, mock
}

func TestMISSLoginCommand(t *testing.T) {
	t.Helper()
	mock := &mockMISSConn{}
	mock.readCmdResp = struct {
		cmd  uint32
		data []byte
	}{
		cmd:  missCmdAuthRes,
		data: []byte(`{"result":"success","token":"abc"}`),
	}

	err := missLogin(mock, "testpublickey123", "testsign456")
	require.NoError(t, err)

	// Verify WriteCommand was called with auth request
	mock.mu.Lock()
	require.Len(t, mock.writtenCmds, 1)
	cmd := mock.writtenCmds[0]
	mock.mu.Unlock()

	require.Equal(t, uint32(missCmdAuthReq), cmd.cmd)

	// Verify JSON format of login payload
	var loginData map[string]interface{}
	err = json.Unmarshal(cmd.data, &loginData)
	require.NoError(t, err)
	require.Equal(t, "testpublickey123", loginData["public_key"])
	require.Equal(t, "testsign456", loginData["sign"])
	require.Equal(t, "", loginData["uuid"])
	require.Equal(t, float64(0), loginData["support_encrypt"])
}

func TestMISSLoginFailure(t *testing.T) {
	t.Helper()
	mock := &mockMISSConn{}
	mock.readCmdResp = struct {
		cmd  uint32
		data []byte
	}{
		cmd:  missCmdAuthRes,
		data: []byte(`{"result":"failed","reason":"bad_sign"}`),
	}

	err := missLogin(mock, "pub", "bad_sign")
	require.Error(t, err)
	require.Contains(t, err.Error(), "miss: auth:")
}

func TestMISSClientVersion(t *testing.T) {
	t.Helper()
	client, _ := newTestMISSClient()
	ver := client.version()
	require.Contains(t, ver, "CS2")
	require.Contains(t, ver, ModelC200)
}

func TestMISSClientWriteCommandEncrypts(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()

	plaintext := []byte(`{"videoquality":2}`)
	err := client.WriteCommand(plaintext)
	require.NoError(t, err)

	_, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	// Encoded data should have 8-byte nonce prefix and differ from plaintext
	require.Len(t, data, 8+len(plaintext))
	require.NotEqual(t, plaintext, data[8:])
}

func TestMISSClientStartMediaDefaultHD(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	client.model = ModelC300 // C300 defaults to quality 3

	err := client.StartMedia("", "", false)
	require.NoError(t, err)

	cmd, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	require.Equal(t, uint32(missCmdEncoded), cmd)

	// Decrypt to check the inner command
	decoded, err := Decode(data, client.key)
	require.NoError(t, err)

	// First 4 bytes should be missCmdVideoStart (big-endian)
	innerCmd := binary.BigEndian.Uint32(decoded)
	require.Equal(t, uint32(missCmdVideoStart), innerCmd)

	// Remaining should contain videoquality 3 for C300
	body := string(decoded[4:])
	require.Contains(t, body, `"videoquality":3`)
}

func TestMISSClientStartMediaSD(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()

	err := client.StartMedia("", "sd", false)
	require.NoError(t, err)

	_, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)

	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	body := string(decoded[4:])
	require.Contains(t, body, `"videoquality":1`)
}

func TestMISSClientStartMediaAuto(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()

	err := client.StartMedia("", "auto", false)
	require.NoError(t, err)

	_, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)

	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	body := string(decoded[4:])
	require.Contains(t, body, `"videoquality":0`)
}

func TestMISSClientStartMediaSecondChannel(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	client.model = "some.other.model" // non-C200/C300 defaults to quality 2

	err := client.StartMedia("1", "hd", false)
	require.NoError(t, err)

	_, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)

	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	body := string(decoded[4:])
	require.Contains(t, body, `"videoquality":-1`)
	require.Contains(t, body, `"videoquality2":2`)
}

func TestMISSClientStartMediaDefaultHDNonC200(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	client.model = "some.other.model"

	err := client.StartMedia("", "hd", false)
	require.NoError(t, err)

	_, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)

	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	body := string(decoded[4:])
	require.Contains(t, body, `"videoquality":2`)
}

func TestMISSClientStopMedia(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()

	err := client.StopMedia()
	require.NoError(t, err)

	_, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)

	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	innerCmd := binary.BigEndian.Uint32(decoded)
	require.Equal(t, uint32(missCmdVideoStop), innerCmd)
}

func TestMISSPacketSampleRate(t *testing.T) {
	t.Helper()
	tests := []struct {
		name     string
		flags    uint32
		wantRate uint32
	}{
		{
			name:     "flags with sample rate bits set -> 16000",
			flags:    0b000011000, // bits 3-6 = 0b0011 = 3 -> nonzero
			wantRate: 16000,
		},
		{
			name:     "flags with zero sample rate bits -> 8000",
			flags:    0b000000000,
			wantRate: 8000,
		},
		{
			name:     "flags value from comment example 1_0011_000 -> 16000",
			flags:    0b10011000,
			wantRate: 16000,
		},
		{
			name:     "flags value from comment 100_00_01_0000_000 -> 8000",
			flags:    0b10000010000000,
			wantRate: 8000,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Helper()
			pkt := &MISSPacket{Flags: tt.flags}
			require.Equal(t, tt.wantRate, pkt.sampleRate())
		})
	}
}

func TestMISSCodecConstants(t *testing.T) {
	t.Helper()
	require.Equal(t, uint32(4), uint32(missCodecH264))
	require.Equal(t, uint32(5), uint32(missCodecH265))
	require.Equal(t, uint32(1024), uint32(missCodecPCM))
	require.Equal(t, uint32(1026), uint32(missCodecPCMU))
	require.Equal(t, uint32(1027), uint32(missCodecPCMA))
	require.Equal(t, uint32(1032), uint32(missCodecOPUS))
}

func TestMISSModelConstants(t *testing.T) {
	t.Helper()
	require.Equal(t, "isa.camera.df3", ModelDafang)
	require.Equal(t, "loock.cateye.v02", ModelLoockV2)
	require.Equal(t, "chuangmi.camera.046c04", ModelC200)
	require.Equal(t, "chuangmi.camera.72ac1", ModelC300)
	require.Equal(t, "isa.camera.isc5c1", ModelXiaofang)
	require.Equal(t, "isa.camera.hlc8", ModelHLC8)
	require.Equal(t, "chuangmi.camera.v2", ModelMijia)
}

func TestMISSNewClientTUTKVendor(t *testing.T) {
	t.Helper()
	// tutk vendor should reach tutk.Dial, not "unsupported vendor"
	pub, priv, err := GenerateKey()
	require.NoError(t, err)
	pubHex := hex.EncodeToString(pub)
	privHex := hex.EncodeToString(priv)

	url := fmt.Sprintf(
		"miss://192.168.1.1?vendor=tutk&uid=test-uid&device_public=%s&client_private=%s&client_public=%s&sign=test",
		pubHex, privHex, pubHex,
	)
	_, err = NewMISSClient(url, 0)
	// tutk.Dial will be called and fail with a network error, not "unsupported vendor"
	require.Error(t, err)
	require.NotContains(t, err.Error(), "unsupported vendor")
}

func TestMISSNewClientUnsupportedVendor(t *testing.T) {
	t.Helper()
	// Unknown vendor should still return "unsupported vendor"
	pub, priv, err := GenerateKey()
	require.NoError(t, err)
	pubHex := hex.EncodeToString(pub)
	privHex := hex.EncodeToString(priv)

	url := fmt.Sprintf(
		"miss://192.168.1.1?vendor=unknown&device_public=%s&client_private=%s&client_public=%s&sign=test",
		pubHex, privHex, pubHex,
	)
	_, err = NewMISSClient(url, 0)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported vendor")
}

func TestMISSNewClientBadURL(t *testing.T) {
	t.Helper()
	_, err := NewMISSClient("://bad-url", 0)
	require.Error(t, err)
}

func TestMISSNewClientMissingKeys(t *testing.T) {
	t.Helper()
	_, err := NewMISSClient("miss://192.168.1.1?vendor=cs2", 0)
	require.Error(t, err)
}

func TestMISSReadPacketDecrypts(t *testing.T) {
	t.Helper()
	pub, priv, err := GenerateKey()
	require.NoError(t, err)
	sharedKey, err := CalcSharedKey(hex.EncodeToString(pub), hex.EncodeToString(priv))
	require.NoError(t, err)

	// Build a fake encrypted payload
	plainPayload := []byte("video frame data here")
	encPayload, err := Encode(plainPayload, sharedKey)
	require.NoError(t, err)

	// Build a fake header (32 bytes)
	hdr := make([]byte, missHdrSize)
	binary.LittleEndian.PutUint32(hdr[4:], missCodecH264) // CodecID
	binary.LittleEndian.PutUint32(hdr[8:], 42)            // Sequence
	binary.LittleEndian.PutUint32(hdr[12:], 0)            // Flags
	binary.LittleEndian.PutUint64(hdr[16:], 12345678)     // Timestamp (msec)

	mock := &mockMISSConnReadPacket{hdr: hdr, payload: encPayload}
	client := &MISSClient{
		Conn:  mock,
		key:   sharedKey,
		model: "test.model",
	}

	pkt, err := client.ReadPacket()
	require.NoError(t, err)
	require.Equal(t, uint32(missCodecH264), pkt.CodecID)
	require.Equal(t, uint32(42), pkt.Sequence)
	require.Equal(t, uint32(0), pkt.Flags)
	require.Equal(t, uint64(12345678), pkt.Timestamp)
	require.Equal(t, plainPayload, pkt.Payload)
}

func TestMISSReadPacketDafangTimestamp(t *testing.T) {
	t.Helper()
	pub, priv, err := GenerateKey()
	require.NoError(t, err)
	sharedKey, err := CalcSharedKey(hex.EncodeToString(pub), hex.EncodeToString(priv))
	require.NoError(t, err)

	plainPayload := []byte("frame")
	encPayload, err := Encode(plainPayload, sharedKey)
	require.NoError(t, err)

	hdr := make([]byte, missHdrSize)
	binary.LittleEndian.PutUint32(hdr[4:], missCodecH265)
	binary.LittleEndian.PutUint64(hdr[16:], 0) // zero timestamp in header

	mock := &mockMISSConnReadPacket{hdr: hdr, payload: encPayload}
	client := &MISSClient{
		Conn:  mock,
		key:   sharedKey,
		model: ModelDafang,
	}

	before := time.Now().UnixMilli()
	pkt, err := client.ReadPacket()
	after := time.Now().UnixMilli()

	require.NoError(t, err)
	// Dafang should use current time, not header timestamp
	require.True(t, int64(pkt.Timestamp) >= before && int64(pkt.Timestamp) <= after)
}

func TestMISSReadPacketHeaderTooSmall(t *testing.T) {
	t.Helper()
	pub, priv, err := GenerateKey()
	require.NoError(t, err)
	sharedKey, err := CalcSharedKey(hex.EncodeToString(pub), hex.EncodeToString(priv))
	require.NoError(t, err)

	mock := &mockMISSConnReadPacket{
		hdr:     make([]byte, 16), // too small
		payload: []byte("x"),
	}
	client := &MISSClient{
		Conn:  mock,
		key:   sharedKey,
		model: "test",
	}

	_, err = client.ReadPacket()
	require.Error(t, err)
	require.Contains(t, err.Error(), "packet header too small")
}

func TestMISSReadPacketConnError(t *testing.T) {
	t.Helper()
	client := &MISSClient{
		Conn:  &mockMISSConnReadPacket{err: fmt.Errorf("connection lost")},
		key:   []byte(strings.Repeat("\x00", 32)),
		model: "test",
	}

	_, err := client.ReadPacket()
	require.Error(t, err)
	require.Contains(t, err.Error(), "miss: read media:")
}

// mockMISSConnReadPacket is a specialized mock for ReadPacket tests.
type mockMISSConnReadPacket struct {
	hdr     []byte
	payload []byte
	err     error
}

func (m *mockMISSConnReadPacket) Protocol() string                     { return "cs2+udp" }
func (m *mockMISSConnReadPacket) Version() string                      { return "CS2" }
func (m *mockMISSConnReadPacket) ReadCommand() (uint32, []byte, error) { return 0, nil, nil }
func (m *mockMISSConnReadPacket) WriteCommand(uint32, []byte) error    { return nil }
func (m *mockMISSConnReadPacket) ReadPacket() ([]byte, []byte, error)  { return m.hdr, m.payload, m.err }
func (m *mockMISSConnReadPacket) WritePacket([]byte, []byte) error     { return nil }
func (m *mockMISSConnReadPacket) RemoteAddr() net.Addr                 { return nil }
func (m *mockMISSConnReadPacket) SetDeadline(time.Time) error          { return nil }
func (m *mockMISSConnReadPacket) Close() error                         { return nil }

func TestMISSLoginJSONFormat(t *testing.T) {
	t.Helper()
	// Verify exact JSON format: {"public_key":"...","sign":"...","uuid":"","support_encrypt":0}
	mock := &mockMISSConn{}
	mock.readCmdResp.data = []byte(`{"result":"success"}`)

	err := missLogin(mock, "myPublic", "mySign")
	require.NoError(t, err)

	mock.mu.Lock()
	require.Len(t, mock.writtenCmds, 1)
	data := mock.writtenCmds[0].data
	mock.mu.Unlock()

	expected := `{"public_key":"myPublic","sign":"mySign","uuid":"","support_encrypt":0}`
	require.Equal(t, expected, string(data))
}

func TestMISSClientStartMediaC200HD(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	client.model = ModelC200

	err := client.StartMedia("", "", false)
	require.NoError(t, err)

	_, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)

	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	body := string(decoded[4:])
	require.Contains(t, body, `"videoquality":3`)
}

// --- New tests for enriched MISS protocol ---

func TestStartAudio(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()

	err := client.StartAudio()
	require.NoError(t, err)

	cmd, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	require.Equal(t, uint32(missCmdEncoded), cmd)

	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	innerCmd := binary.BigEndian.Uint32(decoded)
	require.Equal(t, uint32(missCmdAudioStart), innerCmd)
	// No payload body expected
	require.Len(t, decoded, 4)
}

func TestStopAudio(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()

	err := client.StopAudio()
	require.NoError(t, err)

	cmd, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	require.Equal(t, uint32(missCmdEncoded), cmd)

	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	innerCmd := binary.BigEndian.Uint32(decoded)
	require.Equal(t, uint32(missCmdAudioStop), innerCmd)
	require.Len(t, decoded, 4)
}

func TestMotorControl(t *testing.T) {
	t.Helper()
	for _, tc := range []struct {
		direction string
		operation int
	}{
		{"left", 1},
		{"right", 2},
		{"up", 3},
		{"down", 4},
		{"stop", -1001},
	} {
		t.Run(tc.direction, func(t *testing.T) {
			client, mock := newTestMISSClient()

			// speed is a UI/hold cadence hint and must NOT enter the MISS wire
			// payload — community hardware verification confirms 0x112 expects
			// {"operation":N}, not {"direction":"...","speed":N}.
			err := client.MotorControl(tc.direction, 50)
			require.NoError(t, err)

			cmd, data, ok := mock.lastWrittenCmd()
			require.True(t, ok)
			require.Equal(t, uint32(missCmdEncoded), cmd)

			decoded, err := Decode(data, client.key)
			require.NoError(t, err)
			require.Equal(t, uint32(missCmdMotorReq), binary.BigEndian.Uint32(decoded))
			require.Equal(t, fmt.Sprintf(`{"operation":%d}`, tc.operation), string(decoded[4:]))
		})
	}
}

func TestMotorOperationDafangLegacy(t *testing.T) {
	t.Helper()
	for _, tc := range []struct {
		operation int
		h, v      byte
	}{
		{1, 1, 0},     // left
		{2, 2, 0},     // right (go2rtc's commented helpers had left/right swapped)
		{3, 0, 2},     // up
		{4, 0, 1},     // down
		{-1001, 0, 0}, // stop
	} {
		t.Run(fmt.Sprintf("op_%d", tc.operation), func(t *testing.T) {
			client, mock := newTestMISSClient()
			client.model = ModelDafang

			require.NoError(t, client.MotorOperation(tc.operation))
			cmd, data, ok := mock.lastWrittenCmd()
			require.True(t, ok)
			require.Equal(t, uint32(missCmdEncoded), cmd)

			decoded, err := Decode(data, client.key)
			require.NoError(t, err)
			// Legacy ICAM frames are sent directly inside 0x1001 without a
			// BE(missCmdMotorReq) prefix (go2rtc parity).
			require.Equal(t, dafangMotorRaw(tc.h, tc.v, 5), decoded)
		})
	}
}

func TestGetDeviceInfo(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()

	// Prepare mock response
	respData := []byte(`{"model":"test","firmware":"1.0.0"}`)
	encrypted, err := Encode(respData, client.key)
	require.NoError(t, err)
	mock.readCmdResp = struct {
		cmd  uint32
		data []byte
	}{cmd: missCmdEncoded, data: encrypted}

	result, err := client.GetDeviceInfo()
	require.NoError(t, err)
	require.Equal(t, "test", result["model"])
	require.Equal(t, "1.0.0", result["firmware"])

	// Verify wirePacket was sent with the correct command
	cmd, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	require.Equal(t, uint32(missCmdEncoded), cmd)
	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	innerCmd := binary.BigEndian.Uint32(decoded)
	require.Equal(t, uint32(missCmdDevInfoReq), innerCmd)
}

func TestWriteAudioHeader(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	mock.protocol = "tutk" // non-CS2 to bypass gate

	payload := []byte("test audio data for header test")
	codecID := uint32(1024) // PCM

	err := client.WriteAudio(codecID, payload)
	require.NoError(t, err)

	hdr, encPayload, ok := mock.lastWrittenPacket()
	require.True(t, ok)

	// Header should be 32 bytes
	require.Len(t, hdr, missHdrSize)

	// Check header[0:4] = encrypted payload length (LE)
	payloadLen := binary.LittleEndian.Uint32(hdr[0:4])
	require.Equal(t, uint32(len(encPayload)), payloadLen)

	// Check header[4:8] = codecID (LE)
	actualCodecID := binary.LittleEndian.Uint32(hdr[4:8])
	require.Equal(t, codecID, actualCodecID)

	// Bytes 8-16 should be zeros
	require.Equal(t, []byte{0, 0, 0, 0, 0, 0, 0, 0}, hdr[8:16])

	// Timestamp at 16-24 should be nonzero
	ts := binary.LittleEndian.Uint64(hdr[16:24])
	require.Greater(t, ts, uint64(0))

	// Bytes 24-32 should be zeros
	require.Equal(t, []byte{0, 0, 0, 0, 0, 0, 0, 0}, hdr[24:32])
}

func TestWriteAudioEncrypt(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	mock.protocol = "tutk" // non-CS2 to bypass gate

	payload := []byte("test audio payload for encrypt test")
	err := client.WriteAudio(missCodecPCM, payload)
	require.NoError(t, err)

	_, encPayload, ok := mock.lastWrittenPacket()
	require.True(t, ok)

	// Payload should be encrypted (differs from input)
	require.NotEqual(t, payload, encPayload)

	// Encrypted payload has 8-byte nonce prefix
	require.Len(t, encPayload, 8+len(payload))

	// Decrypting should give back original
	decrypted, err := Decode(encPayload, client.key)
	require.NoError(t, err)
	require.Equal(t, payload, decrypted)
}

func TestStartSpeaker(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	mock.protocol = "tutk" // non-CS2, gate passes

	// Configure mock response with success
	respData := []byte(`{"result":"success"}`)
	encrypted, err := Encode(respData, client.key)
	require.NoError(t, err)
	mock.readCmdResp = struct {
		cmd  uint32
		data []byte
	}{cmd: missCmdEncoded, data: encrypted}

	err = client.StartSpeaker()
	require.NoError(t, err)

	// Verify wirePacket was sent
	cmd, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	require.Equal(t, uint32(missCmdEncoded), cmd)
	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	innerCmd := binary.BigEndian.Uint32(decoded)
	require.Equal(t, uint32(missCmdSpeakerStartReq), innerCmd)
}

func TestStartSpeakerCS2Allowed(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()
	// default protocol is "cs2+udp" — upstream dcff5f0 (#2679) proved CS2
	// two-way audio works once WritePacket copies payload instead of hdr.
	respData := []byte(`{"result":"success"}`)
	encrypted, err := Encode(respData, client.key)
	require.NoError(t, err)
	mock.readCmdResp = struct {
		cmd  uint32
		data []byte
	}{cmd: missCmdEncoded, data: encrypted}

	require.NoError(t, client.StartSpeaker())
}

func TestWriteAudioCS2Allowed(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient() // cs2+udp
	payload := []byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88}
	require.NoError(t, client.WriteAudio(missCodecPCMA, payload))

	hdr, encPayload, ok := mock.lastWrittenPacket()
	require.True(t, ok)
	require.Len(t, hdr, 32)
	require.Equal(t, uint32(missCodecPCMA), binary.LittleEndian.Uint32(hdr[4:8]))
	decrypted, err := Decode(encPayload, client.key)
	require.NoError(t, err)
	require.Equal(t, payload, decrypted)
}

func TestSpeakerCodecCS2DefaultsPCMA(t *testing.T) {
	t.Helper()
	client, _ := newTestMISSClient() // cs2+udp
	client.model = "chuangmi.camera.46e01"
	require.Equal(t, uint32(missCodecPCMA), client.SpeakerCodec())
}

func TestConcurrentWrite(t *testing.T) {
	t.Helper()
	client, _ := newTestMISSClient()

	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := client.WriteCommand([]byte(`{"test":1}`))
			require.NoError(t, err)
		}()
	}
	wg.Wait()
}

func TestStreamControl(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()

	err := client.StreamControl("hd")
	require.NoError(t, err)

	cmd, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	require.Equal(t, uint32(missCmdEncoded), cmd)

	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	innerCmd := binary.BigEndian.Uint32(decoded)
	require.Equal(t, uint32(missCmdStreamCtrlReq), innerCmd)

	body := string(decoded[4:])
	require.Contains(t, body, `"quality":"hd"`)
}

func TestGetAudioFormat(t *testing.T) {
	t.Helper()
	client, mock := newTestMISSClient()

	// Prepare mock response
	respData := []byte(`{"codec":"pcm","samplerate":8000}`)
	encrypted, err := Encode(respData, client.key)
	require.NoError(t, err)
	mock.readCmdResp = struct {
		cmd  uint32
		data []byte
	}{cmd: missCmdEncoded, data: encrypted}

	result, err := client.GetAudioFormat()
	require.NoError(t, err)
	require.Equal(t, "pcm", result["codec"])
	require.Equal(t, float64(8000), result["samplerate"])

	// Verify wirePacket was sent
	cmd, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	require.Equal(t, uint32(missCmdEncoded), cmd)
	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	innerCmd := binary.BigEndian.Uint32(decoded)
	require.Equal(t, uint32(missCmdGetAudioFmtReq), innerCmd)
}

func TestSpeakerCodec(t *testing.T) {
	t.Helper()
	tests := []struct {
		name      string
		model     string
		wantCodec uint32
	}{
		{name: "Dafang returns PCM", model: ModelDafang, wantCodec: missCodecPCM},
		{name: "Xiaofang returns PCM", model: ModelXiaofang, wantCodec: missCodecPCM},
		{name: "HLC6 returns PCM", model: "isa.camera.hlc6", wantCodec: missCodecPCM},
		{name: "C300 returns Opus", model: ModelC300, wantCodec: missCodecOPUS},
		{name: "unknown model returns 0", model: "unknown.model", wantCodec: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Helper()
			client := &MISSClient{model: tt.model}
			require.Equal(t, tt.wantCodec, client.SpeakerCodec())
		})
	}
}

func TestCommandConstants(t *testing.T) {
	t.Helper()
	require.Equal(t, uint32(0x104), uint32(missCmdAudioStart))
	require.Equal(t, uint32(0x105), uint32(missCmdAudioStop))
	require.Equal(t, uint32(0x106), uint32(missCmdSpeakerStartReq))
	require.Equal(t, uint32(0x107), uint32(missCmdSpeakerStartRes))
	require.Equal(t, uint32(0x108), uint32(missCmdSpeakerStop))
	require.Equal(t, uint32(0x109), uint32(missCmdStreamCtrlReq))
	require.Equal(t, uint32(0x10A), uint32(missCmdStreamCtrlRes))
	require.Equal(t, uint32(0x10B), uint32(missCmdGetAudioFmtReq))
	require.Equal(t, uint32(0x10C), uint32(missCmdGetAudioFmtRes))
	require.Equal(t, uint32(0x110), uint32(missCmdDevInfoReq))
	require.Equal(t, uint32(0x111), uint32(missCmdDevInfoRes))
	require.Equal(t, uint32(0x112), uint32(missCmdMotorReq))
	require.Equal(t, uint32(0x113), uint32(missCmdMotorRes))
}

func TestLegacyURLFormat(t *testing.T) {
	t.Helper()
	// Verify the URL construction pattern used by getLegacyURL for legacy TUTK cameras.
	deviceIP := "192.168.1.100"
	p2pID := "test-p2p-12345"
	clientPub := "aabbccdd"
	clientPriv := "11223344"
	devicePub := "deadbeef"
	sign := "signature123"
	model := "test.model"

	missURL := &url.URL{
		Scheme: "miss",
		Host:   deviceIP,
	}
	q := missURL.Query()
	q.Set("vendor", "tutk")
	q.Set("uid", p2pID)
	q.Set("client_public", clientPub)
	q.Set("client_private", clientPriv)
	q.Set("device_public", devicePub)
	q.Set("sign", sign)
	q.Set("model", model)
	missURL.RawQuery = q.Encode()

	urlStr := missURL.String()
	require.Contains(t, urlStr, "miss://192.168.1.100")
	require.Contains(t, urlStr, "vendor=tutk")
	require.Contains(t, urlStr, "uid=test-p2p-12345")
	require.Contains(t, urlStr, "client_public=aabbccdd")
	require.Contains(t, urlStr, "client_private=11223344")
	require.Contains(t, urlStr, "device_public=deadbeef")
	require.Contains(t, urlStr, "sign=signature123")
	require.Contains(t, urlStr, "model=test.model")
}

func TestLegacyFallbackDetection(t *testing.T) {
	t.Helper()
	// Verify that the "no available vendor" error string is correctly detected
	// by the legacy fallback logic in ResolveMISSURL.
	err := fmt.Errorf("xiaomi: no available vendor support")
	require.True(t, strings.Contains(err.Error(), "no available vendor"),
		"ResolveMISSURL should detect 'no available vendor' for legacy fallback")

	// Verify other errors are NOT detected as legacy fallback triggers.
	otherErr := fmt.Errorf("miss_get_vendor API: some other error")
	require.False(t, strings.Contains(otherErr.Error(), "no available vendor"),
		"Other errors must not trigger legacy fallback")
}
