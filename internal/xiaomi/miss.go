// SPDX-License-Identifier: MIT
//
// Xiaomi MISS protocol client adapted from go2rtc (https://github.com/AlexxIT/go2rtc)
// Copyright (c) go2rtc contributors
// Licensed under the MIT License.

package xiaomi

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/tutk"
)

// MISS protocol command constants.
const (
	missCmdAuthReq    = 0x100
	missCmdAuthRes    = 0x101
	missCmdVideoStart = 0x102
	missCmdVideoStop  = 0x103

	missCmdAudioStart      = 0x104
	missCmdAudioStop       = 0x105
	missCmdSpeakerStartReq = 0x106
	missCmdSpeakerStartRes = 0x107
	missCmdSpeakerStop     = 0x108
	missCmdStreamCtrlReq   = 0x109
	missCmdStreamCtrlRes   = 0x10A
	missCmdGetAudioFmtReq  = 0x10B
	missCmdGetAudioFmtRes  = 0x10C
	missCmdPlaybackReq     = 0x10D
	missCmdPlaybackRes     = 0x10E
	missCmdDevInfoReq      = 0x110
	missCmdDevInfoRes      = 0x111
	missCmdMotorReq        = 0x112
	missCmdMotorRes        = 0x113

	missCmdEncoded = 0x1001
)

// MISS codec ID constants (from producer.go).
const (
	missCodecH264 = 4
	missCodecH265 = 5
	missCodecPCM  = 1024
	missCodecPCMU = 1026
	missCodecPCMA = 1027
	missCodecOPUS = 1032
)

// Known Xiaomi camera model identifiers.
const (
	ModelDafang   = "isa.camera.df3"
	ModelLoockV2  = "loock.cateye.v02"
	ModelC200     = "chuangmi.camera.046c04"
	ModelC300     = "chuangmi.camera.72ac1"
	ModelXiaofang = "isa.camera.isc5c1"
	ModelHLC8     = "isa.camera.hlc8"
	ModelMijia    = "chuangmi.camera.v2"
	ModelC300v2   = "xiaomi.camera.c01a01"
	ModelYunluP50 = "yunlu.door.sd2106"
)

// missHdrSize is the size of a MISS media packet header.
const missHdrSize = 32

// MISSConn is the interface for a MISS protocol transport connection.
// CS2Conn implements this interface.
type MISSConn interface {
	Protocol() string
	Version() string
	ReadCommand() (cmd uint32, data []byte, err error)
	WriteCommand(cmd uint32, data []byte) error
	ReadPacket() (hdr, payload []byte, err error)
	WritePacket(hdr, payload []byte) error
	RemoteAddr() net.Addr
	SetDeadline(t time.Time) error
	Close() error
}

// MISSClient wraps a MISSConn with encryption and protocol logic.
type MISSClient struct {
	Conn    MISSConn
	key     []byte
	model   string
	subdid  string // camera DID behind a hub (mxiang.camera.mwc10)
	writeMu sync.Mutex

	respMu       sync.Mutex
	cmdSubs      map[chan MISSCommand]struct{}
	cmdLoopOnce  sync.Once
	cmdLoopState atomic.Bool

	rdtMu sync.Mutex
	rdt   chan []byte
}

// MISSCommand is a decrypted command response received on channel 0.
type MISSCommand struct {
	Cmd  uint32
	Data []byte
}

// SubscribeCommands registers a listener for decrypted channel-0 command
// replies (e.g. 0x113 motor position feedback and tracking notifications).
func (c *MISSClient) SubscribeCommands() chan MISSCommand {
	ch := make(chan MISSCommand, 16)
	c.respMu.Lock()
	if c.cmdSubs == nil {
		c.cmdSubs = make(map[chan MISSCommand]struct{})
	}
	c.cmdSubs[ch] = struct{}{}
	c.respMu.Unlock()
	return ch
}

func (c *MISSClient) UnsubscribeCommands(ch chan MISSCommand) {
	c.respMu.Lock()
	delete(c.cmdSubs, ch)
	c.respMu.Unlock()
}

func (c *MISSClient) broadcastCommand(cmd MISSCommand) {
	c.respMu.Lock()
	defer c.respMu.Unlock()
	for ch := range c.cmdSubs {
		select {
		case ch <- cmd:
		default:
			// Drop oldest notification so a slow subscriber never blocks the
			// command reader (which also serves GetDeviceInfo/GetPosition).
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- cmd:
			default:
			}
		}
	}
}

// readCommand reads and decrypts one channel-0 command response, normalizing
// big-endian/little-endian 0x1001 encoding and trailing NUL bytes, then
// broadcasts it to subscribers. All MISS callers must use this method so
// command responses are never consumed without delivering 0x113 feedback.
func (c *MISSClient) readCommand() (uint32, []byte, error) {
	cmd, data, err := c.Conn.ReadCommand()
	if err != nil {
		return 0, nil, err
	}
	if cmd == missCmdEncoded || cmd == 0 {
		decoded, err := Decode(data, c.key)
		if err != nil {
			return 0, nil, err
		}
		data = bytes.TrimRight(decoded, "\x00")
		if len(data) >= 4 && data[0] != '{' {
			inner := binary.BigEndian.Uint32(data[:4])
			if inner >= 0x100 && inner <= 0x2000 {
				cmd = inner
				data = data[4:]
			}
		}
	}
	c.broadcastCommand(MISSCommand{Cmd: cmd, Data: bytes.Clone(data)})
	return cmd, data, nil
}

// XiaomiPTZPosition is the parsed 0x113 motor position report.
type XiaomiPTZPosition struct {
	Pan       float64 // angle or xAngle (degrees / normalized position)
	Tilt      float64 // elevation or yAngle
	X         int     // CW-series raw x coordinate (when reported)
	Y         int     // CW-series raw y coordinate
	Scale     int     // CW-series scale / zoom x10
	Ret       int
	Available bool
}

// GetPosition queries the camera's current PTZ position via 0x112 operation 6
// and reads the 0x113 response (hardware-verified on C301/c01a01).
func (c *MISSClient) GetPosition() (XiaomiPTZPosition, error) {
	if err := c.wirePacket(missCmdMotorReq, []byte(`{"operation":6}`)); err != nil {
		return XiaomiPTZPosition{}, err
	}
	type result struct {
		cmd  uint32
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		cmd, data, err := c.readCommand()
		ch <- result{cmd, data, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return XiaomiPTZPosition{}, fmt.Errorf("miss: get position: %w", r.err)
		}
		var v struct {
			Angle     *float64 `json:"angle"`
			Elevation *float64 `json:"elevation"`
			XAngle    *float64 `json:"xAngle"`
			YAngle    *float64 `json:"yAngle"`
			X         *int     `json:"x"`
			Y         *int     `json:"y"`
			Scale     *int     `json:"scale"`
			Ret       int      `json:"ret"`
		}
		if err := json.Unmarshal(r.data, &v); err != nil {
			return XiaomiPTZPosition{}, fmt.Errorf("miss: parse position: %w", err)
		}
		pos := XiaomiPTZPosition{Ret: v.Ret, Available: true}
		if v.Angle != nil {
			pos.Pan = *v.Angle
		} else if v.XAngle != nil {
			pos.Pan = *v.XAngle
		}
		if v.Elevation != nil {
			pos.Tilt = *v.Elevation
		} else if v.YAngle != nil {
			pos.Tilt = *v.YAngle
		}
		if v.X != nil {
			pos.X = *v.X
		}
		if v.Y != nil {
			pos.Y = *v.Y
		}
		if v.Scale != nil {
			pos.Scale = *v.Scale
		}
		return pos, nil
	case <-time.After(1500 * time.Millisecond):
		return XiaomiPTZPosition{}, fmt.Errorf("miss: get position timed out")
	}
}

// MISSPacket is a decoded media packet from a Xiaomi camera.
type MISSPacket struct {
	CodecID   uint32
	Sequence  uint32
	Flags     uint32
	Timestamp uint64 // msec
	Payload   []byte
}

// sampleRate returns the audio sample rate derived from packet flags.
func (p *MISSPacket) sampleRate() uint32 {
	v := (p.Flags >> 3) & 0b1111
	if v != 0 {
		return 16000
	}
	return 8000
}

// NewMISSClient parses a MISS URL, establishes a CS2 connection, and performs login.
// URL format: miss://host?vendor=cs2&device_public=...&client_private=...&client_public=...&sign=...&model=...
func NewMISSClient(rawURL string, idleTimeout time.Duration) (*MISSClient, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}

	// 1. Calculate shared encryption key.
	query := u.Query()
	key, err := CalcSharedKey(query.Get("device_public"), query.Get("client_private"))
	if err != nil {
		return nil, err
	}

	model := query.Get("model")

	// 2. Establish transport connection.
	var conn MISSConn
	switch s := query.Get("vendor"); s {
	case "cs2":
		conn, err = CS2Dial(u.Host, query.Get("transport"), idleTimeout)
	case "tutk":
		conn, err = tutk.Dial(u.Host, query.Get("uid"), "Miss", "client")
	default:
		err = fmt.Errorf("miss: unsupported vendor %q", s)
	}

	if err != nil {
		return nil, err
	}

	// Identify the peer in CS2 control-write failure logs ("model@host",
	// #503) so PONG/DrwAck write errors can be correlated with the camera.
	if cs2c, ok := conn.(*CS2Conn); ok {
		cs2c.LogKey = model + "@" + u.Host
	}

	// 3. Login with credentials.
	err = missLogin(conn, query.Get("client_public"), query.Get("sign"))
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	c := &MISSClient{Conn: conn, key: key, model: model, subdid: query.Get("subdid")}
	c.startCommandLoop()
	c.startRDTLoop()
	return c, nil
}

// startCommandLoop continuously drains channel 0 so responses (0x113 motor
// feedback, 0x10E playback responses, camera tracking notifications) are never
// lost to an unread pop buffer and are broadcast to subscribers.
func (c *MISSClient) startCommandLoop() {
	c.cmdLoopOnce.Do(func() {
		c.cmdLoopState.Store(true)
		go func() {
			for {
				if _, _, err := c.readCommand(); err != nil {
					c.cmdLoopState.Store(false)
					return
				}
			}
		}()
	})
}

func (c *MISSClient) commandLoopActive() bool { return c.cmdLoopState.Load() }

// missLogin sends the authentication request and verifies the response.
func missLogin(conn MISSConn, clientPublic, sign string) error {
	s := fmt.Sprintf(`{"public_key":"%s","sign":"%s","uuid":"","support_encrypt":0}`, clientPublic, sign)
	if err := conn.WriteCommand(missCmdAuthReq, []byte(s)); err != nil {
		return err
	}

	_, data, err := conn.ReadCommand()
	if err != nil {
		return err
	}

	if !bytes.Contains(data, []byte(`"result":"success"`)) {
		return fmt.Errorf("miss: auth: %s", data)
	}

	return nil
}

// version returns a human-readable protocol + model version string.
func (c *MISSClient) version() string {
	return fmt.Sprintf("%s (%s)", c.Conn.Version(), c.model)
}

// wirePacket builds, encrypts, and sends a MISS WirePacket command.
// It acquires writeMu to serialize concurrent writes.
func (c *MISSClient) wirePacket(cmd uint32, data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	buf := binary.BigEndian.AppendUint32(nil, cmd)
	buf = append(buf, data...)
	encrypted, err := Encode(buf, c.key)
	if err != nil {
		return err
	}
	return c.Conn.WriteCommand(missCmdEncoded, encrypted)
}

// WriteCommand encrypts data and sends it as an encoded command.
// It acquires writeMu to serialize concurrent writes.
func (c *MISSClient) WriteCommand(data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	data, err := Encode(data, c.key)
	if err != nil {
		return err
	}
	return c.Conn.WriteCommand(missCmdEncoded, data)
}

// StartMedia sends the video start command for the given channel and quality.
// When audioEnabled is true, the enableaudio flag is included so the camera
// sends audio packets alongside video.
// Quality: "auto"=0, "sd"=1, "hd"=2 (or 3 for C200/C300), default="hd".
func (c *MISSClient) StartMedia(channel, quality string, audioEnabled bool) error {
	// Battery cameras behind a hub: the hub selects the sub-camera by DID.
	if c.subdid != "" {
		audioFlag := "0"
		if audioEnabled {
			audioFlag = "1"
		}
		data := binary.BigEndian.AppendUint32(nil, missCmdVideoStart)
		data = fmt.Appendf(data, `{"enableaudio":%s,"subdid":"%s"}`, audioFlag, c.subdid)
		return c.WriteCommand(data)
	}

	// 0 - auto, 1 - sd, 2 - hd, default - hd
	switch quality {
	case "", "hd":
		// Different models require different default quality settings.
		switch c.model {
		case ModelC200, ModelC300, ModelC300v2:
			quality = "3"
		default:
			quality = "2"
		}

	case "sd":
		quality = "1"
	case "auto":
		quality = "0"
	}

	// enableaudio: "1" = on, "0" = off (default on for most cameras)
	audioFlag := "0"
	if audioEnabled {
		audioFlag = "1"
	}
	// Issue #167 field-test knob: go2rtc always sends enableaudio=1; we send 0
	// when per-camera audio is disabled. Some firmwares treat an audio-less
	// session differently, so XIAOMI_MISS_ENABLEAUDIO=1 forces the flag on
	// without changing how packets are consumed locally.
	if os.Getenv("XIAOMI_MISS_ENABLEAUDIO") == "1" {
		audioFlag = "1"
	}

	data := binary.BigEndian.AppendUint32(nil, missCmdVideoStart)
	switch channel {
	case "", "0":
		data = fmt.Appendf(data, `{"videoquality":%s,"enableaudio":%s}`, quality, audioFlag)
	default:
		data = fmt.Appendf(data, `{"videoquality":-1,"videoquality2":%s,"enableaudio":%s}`, quality, audioFlag)
	}
	return c.WriteCommand(data)
}

// StopMedia sends the video stop command.
func (c *MISSClient) StopMedia() error {
	data := binary.BigEndian.AppendUint32(nil, missCmdVideoStop)
	if c.subdid != "" {
		data = fmt.Appendf(data, `{"videoquality":0,"enableaudio":0,"subdid":"%s"}`, c.subdid)
	}
	return c.WriteCommand(data)
}

// StartAudio sends the audio start command.
func (c *MISSClient) StartAudio() error {
	return c.wirePacket(missCmdAudioStart, nil)
}

// StopAudio sends the audio stop command.
func (c *MISSClient) StopAudio() error {
	return c.wirePacket(missCmdAudioStop, nil)
}

// MISS motor operation codes (Mi Home app / go2rtc PR #2531, hardware-verified
// across CS2 PT cameras and legacy miIO set_motor).
const (
	missMotorLeft  = 1
	missMotorRight = 2
	missMotorUp    = 3
	missMotorDown  = 4
	missMotorStop  = -1001
)

func motorOperationFromDirection(direction string) (int, error) {
	switch direction {
	case "left":
		return missMotorLeft, nil
	case "right":
		return missMotorRight, nil
	case "up":
		return missMotorUp, nil
	case "down":
		return missMotorDown, nil
	case "stop":
		return missMotorStop, nil
	default:
		return 0, fmt.Errorf("xiaomi: unsupported motor direction %q", direction)
	}
}

// MotorControl sends a motor command for the given direction. Speed is kept in
// the API signature for the hold-cadence layer; modern MISS firmware ignores a
// speed field and expects {"operation":N} only.
func (c *MISSClient) MotorControl(direction string, speed int) error {
	operation, err := motorOperationFromDirection(direction)
	if err != nil {
		return err
	}
	return c.MotorOperation(operation)
}

// MotorOperation sends a MISS motor operation on the existing encrypted session.
// Dafang/Xiaofang legacy firmware uses the ICAM raw motor command instead and
// requires an explicit stop; modern CS2 cameras step once per operation.
func (c *MISSClient) MotorOperation(operation int) error {
	switch c.model {
	case ModelDafang, ModelXiaofang:
		var h, v byte
		const speed = 5 // 1..9; hardware-verified on isa.camera.df3
		switch operation {
		case missMotorLeft:
			h = 1
		case missMotorRight:
			h = 2
		case missMotorUp:
			v = 2
		case missMotorDown:
			v = 1
		case missMotorStop:
			h, v = 0, 0
		default:
			return fmt.Errorf("xiaomi: unsupported motor operation %d", operation)
		}
		return c.WriteCommand(dafangMotorRaw(h, v, speed))
	default:
		return c.wirePacket(missCmdMotorReq, fmt.Appendf(nil, `{"operation":%d}`, operation))
	}
}

// dafangMotorRaw builds the hex-encoded ICAM motor frame used by legacy
// Dafang/Xiaofang firmware (go2rtc issue #2162 hardware findings).
func dafangMotorRaw(horizontal, vertical, speed byte) []byte {
	payload := tutk.ICAM(0xff2404, horizontal, vertical, speed)
	data := make([]byte, 4+len(payload)*2)
	copy(data, "\x7f\xff\xff\xff")
	hex.Encode(data[4:], payload)
	return data
}

// Command sends an arbitrary encrypted MISS command on the existing session.
func (c *MISSClient) Command(cmd uint32, payload []byte) error {
	return c.wirePacket(cmd, payload)
}

// GetDeviceInfo requests device information and returns the parsed response.
func (c *MISSClient) GetDeviceInfo() (map[string]interface{}, error) {
	if err := c.wirePacket(missCmdDevInfoReq, nil); err != nil {
		return nil, err
	}
	_, decrypted, err := c.readCommand()
	if err != nil {
		return nil, fmt.Errorf("miss: get device info: %w", err)
	}
	var result map[string]interface{}
	if err := json.Unmarshal(decrypted, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// StreamControl sends a stream control command with the given quality.
func (c *MISSClient) StreamControl(quality string) error {
	body := fmt.Sprintf(`{"quality":"%s"}`, quality)
	return c.wirePacket(missCmdStreamCtrlReq, []byte(body))
}

// GetAudioFormat requests audio format information and returns the parsed response.
func (c *MISSClient) GetAudioFormat() (map[string]interface{}, error) {
	if err := c.wirePacket(missCmdGetAudioFmtReq, nil); err != nil {
		return nil, err
	}
	_, decrypted, err := c.readCommand()
	if err != nil {
		return nil, fmt.Errorf("miss: get audio format: %w", err)
	}
	var result map[string]interface{}
	if err := json.Unmarshal(decrypted, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// StartSpeaker starts two-way audio speaker playback.
// Works on both TUTK and CS2 transports after the CS2 WritePacket payload fix.
func (c *MISSClient) StartSpeaker() error {
	if err := c.wirePacket(missCmdSpeakerStartReq, nil); err != nil {
		return err
	}
	_, decrypted, err := c.readCommand()
	if err != nil {
		return fmt.Errorf("miss: start speaker: %w", err)
	}
	if !bytes.Contains(decrypted, []byte("success")) {
		return fmt.Errorf("miss: start speaker: %s", decrypted)
	}
	return nil
}

// SpeakerCodec returns the audio codec ID for speaker output based on camera
// model and transport. CS2 cameras default to PCMA (40ms frames), matching
// upstream go2rtc backchannel.go; TUTK legacy models use PCM or Opus.
func (c *MISSClient) SpeakerCodec() uint32 {
	switch c.model {
	case ModelDafang, ModelXiaofang, "isa.camera.hlc6":
		return missCodecPCM // 1024
	case ModelC300:
		return missCodecOPUS // 1032
	default:
		if c.Conn != nil && strings.HasPrefix(c.Conn.Protocol(), "cs2") {
			return missCodecPCMA // 1027
		}
		return 0
	}
}

// WriteAudio encrypts and sends an audio packet for two-way audio playback.
func (c *MISSClient) WriteAudio(codecID uint32, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	encrypted, err := Encode(payload, c.key)
	if err != nil {
		return err
	}

	n := uint32(len(encrypted))
	header := make([]byte, missHdrSize)
	binary.LittleEndian.PutUint32(header[0:4], n)
	binary.LittleEndian.PutUint32(header[4:8], codecID)
	// header[8:16] stays zero
	binary.LittleEndian.PutUint64(header[16:24], uint64(time.Now().UnixMilli()))
	// header[24:32] stays zero
	return c.Conn.WritePacket(header, encrypted)
}

// ReadPacket reads and decrypts a media packet from the connection.
func (c *MISSClient) ReadPacket() (*MISSPacket, error) {
	hdr, payload, err := c.Conn.ReadPacket()
	if err != nil {
		return nil, fmt.Errorf("miss: read media: %w", err)
	}

	if len(hdr) < missHdrSize {
		return nil, fmt.Errorf("miss: packet header too small")
	}

	payload, err = Decode(payload, c.key)
	if err != nil {
		return nil, err
	}

	pkt := &MISSPacket{
		CodecID:  binary.LittleEndian.Uint32(hdr[4:]),
		Sequence: binary.LittleEndian.Uint32(hdr[8:]),
		Flags:    binary.LittleEndian.Uint32(hdr[12:]),
		Payload:  payload,
	}

	// Model-specific timestamp handling.
	switch c.model {
	case ModelDafang, ModelXiaofang, ModelLoockV2:
		// Dafang has ts in sec, LoockV2 has ts in msec for video but zero for audio.
		pkt.Timestamp = uint64(time.Now().UnixMilli())
	case ModelYunluP50:
		// YunluP50 reports microseconds (go2rtc cef4457, #2477)
		pkt.Timestamp = binary.LittleEndian.Uint64(hdr[16:]) / 1000
	default:
		pkt.Timestamp = binary.LittleEndian.Uint64(hdr[16:])
	}

	return pkt, nil
}
