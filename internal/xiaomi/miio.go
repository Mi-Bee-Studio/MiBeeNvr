// SPDX-License-Identifier: MIT
//
// Minimal miIO UDP 54321 local protocol client (OpenMiHome/mihome-binary-protocol
// public documentation). Used for legacy Xiaomi cameras that expose miIO
// control (set_motor / set_light / alarm_sound). Independent Go implementation;
// no third-party GPL code copied.

package xiaomi

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

const (
	miIOHeaderSize  = 32
	miIOMagic       = 0x2131
	miIOHelloPacket = "21310020ffffffffffffffffffffffffffffffff"
)

func miIOCryptKey(token []byte) []byte {
	sum := md5.Sum(token)
	return sum[:]
}

func miIOCryptIV(key, token []byte) []byte {
	h := md5.New()
	_, _ = h.Write(key)
	_, _ = h.Write(token)
	return h.Sum(nil)
}

func miIOEncrypt(plaintext, token []byte) ([]byte, error) {
	key := miIOCryptKey(token)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	iv := miIOCryptIV(key, token)
	pad := aes.BlockSize - len(plaintext)%aes.BlockSize
	buf := append([]byte(nil), plaintext...)
	for range pad {
		buf = append(buf, byte(pad))
	}
	out := make([]byte, len(buf))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, buf)
	return out, nil
}

func miIODecrypt(ciphertext, token []byte) ([]byte, error) {
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, errors.New("miio: invalid ciphertext length")
	}
	key := miIOCryptKey(token)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, miIOCryptIV(key, token)).CryptBlocks(out, ciphertext)
	if pad := int(out[len(out)-1]); pad >= 1 && pad <= aes.BlockSize {
		out = out[:len(out)-pad]
	}
	return out, nil
}

// BuildMIIOPacket constructs a checksummed miIO UDP frame.
func BuildMIIOPacket(deviceID, stamp uint32, plaintext, token []byte) ([]byte, error) {
	encrypted, err := miIOEncrypt(plaintext, token)
	if err != nil {
		return nil, err
	}
	packet := make([]byte, miIOHeaderSize+len(encrypted)+16)
	binary.BigEndian.PutUint16(packet[0:], miIOMagic)
	binary.BigEndian.PutUint16(packet[2:], uint16(len(packet)))
	binary.BigEndian.PutUint32(packet[8:], deviceID)
	binary.BigEndian.PutUint32(packet[12:], stamp)
	copy(packet[miIOHeaderSize:], encrypted)
	sum := md5.Sum(packet[:miIOHeaderSize+len(encrypted)])
	copy(packet[miIOHeaderSize+len(encrypted):], sum[:])
	return packet, nil
}

// ParseMIIOPacket validates the frame header/checksum and decrypts the payload.
func ParseMIIOPacket(packet, token []byte) (deviceID, stamp uint32, plaintext []byte, err error) {
	if len(packet) < miIOHeaderSize+16 {
		return 0, 0, nil, errors.New("miio: short packet")
	}
	if binary.BigEndian.Uint16(packet[0:]) != miIOMagic {
		return 0, 0, nil, errors.New("miio: bad magic")
	}
	if int(binary.BigEndian.Uint16(packet[2:])) != len(packet) {
		return 0, 0, nil, errors.New("miio: length mismatch")
	}
	bodyLen := len(packet) - 16
	sum := md5.Sum(packet[:bodyLen])
	if string(sum[:]) != string(packet[bodyLen:]) {
		return 0, 0, nil, errors.New("miio: checksum mismatch")
	}
	plaintext, err = miIODecrypt(packet[miIOHeaderSize:bodyLen], token)
	if err != nil {
		return 0, 0, nil, err
	}
	return binary.BigEndian.Uint32(packet[8:]), binary.BigEndian.Uint32(packet[12:]), plaintext, nil
}

// MIIOClient is a minimal local miIO JSON-RPC client.
type MIIOClient struct {
	conn     *net.UDPConn
	addr     *net.UDPAddr
	token    []byte
	deviceID uint32
	nextID   int
	mu       sync.Mutex
}

// DialMIIO performs the UDP 54321 hello handshake and returns a client.
func DialMIIO(host string, tokenHex string, timeout time.Duration) (*MIIOClient, error) {
	return DialMIIOAddr(net.JoinHostPort(host, "54321"), tokenHex, timeout)
}

// DialMIIOAddr performs the hello handshake against an explicit host:port.
func DialMIIOAddr(hostPort, tokenHex string, timeout time.Duration) (*MIIOClient, error) {
	token, err := hexDecodeToken(tokenHex)
	if err != nil {
		return nil, err
	}
	addr, err := net.ResolveUDPAddr("udp4", hostPort)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	hello, err := hexDecodeToken(miIOHelloPacket)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := conn.Write(hello); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("miio: hello: %w", err)
	}
	devID, _, plaintext, err := ParseMIIOPacket(buf[:n], token)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("miio: hello response: %w", err)
	}
	var v struct {
		Result []struct {
			Token string `json:"token"`
		} `json:"result"`
	}
	if err := json.Unmarshal(plaintext, &v); err == nil && len(v.Result) > 0 && v.Result[0].Token != "" {
		if refreshed, err := hexDecodeToken(v.Result[0].Token); err == nil && len(refreshed) == 16 {
			token = refreshed
		}
	}
	_ = conn.SetDeadline(time.Time{})
	return &MIIOClient{conn: conn, addr: addr, token: token, deviceID: devID}, nil
}

func hexDecodeToken(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		return nil, errors.New("miio: odd-length hex token")
	}
	out := make([]byte, len(s)/2)
	for i := 0; i < len(out); i++ {
		var b byte
		if _, err := fmt.Sscanf(s[i*2:i*2+2], "%02x", &b); err != nil {
			return nil, fmt.Errorf("miio: invalid hex token at byte %d", i)
		}
		out[i] = b
	}
	return out, nil
}

// Call sends a miIO JSON-RPC method and returns the decrypted response.
func (c *MIIOClient) Call(method string, params any, timeout time.Duration) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	body, err := json.Marshal(map[string]any{
		"id": c.nextID, "method": method, "params": params,
	})
	if err != nil {
		return nil, err
	}
	stamp := uint32(time.Now().Unix())
	packet, err := BuildMIIOPacket(c.deviceID, stamp, body, c.token)
	if err != nil {
		return nil, err
	}
	if _, err := c.conn.Write(packet); err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	_ = c.conn.SetDeadline(time.Now().Add(timeout))
	defer func() { _ = c.conn.SetDeadline(time.Time{}) }()

	buf := make([]byte, 4096)
	n, err := c.conn.Read(buf)
	if err != nil {
		return nil, err
	}
	_, _, plaintext, err := ParseMIIOPacket(buf[:n], c.token)
	return plaintext, err
}

// SetMotor sends a legacy miIO set_motor command (1=left 2=right 3=up 4=down).
func (c *MIIOClient) SetMotor(operation int) error {
	_, err := c.Call("set_motor", []any{map[string]int{"operation": operation}}, 0)
	return err
}

// SetLight toggles the camera indicator light on legacy miIO cameras.
func (c *MIIOClient) SetLight(on bool) error {
	method := "set_light_off"
	if on {
		method = "set_light_on"
	}
	_, err := c.Call(method, []any{}, 0)
	return err
}

// Close closes the UDP socket.
func (c *MIIOClient) Close() error { return c.conn.Close() }
