package xiaomi

import (
	"fmt"
	"time"
)

// Device-control surface of the Xiaomi recorder: motor/PTZ commands, position
// feedback, device info, two-way audio (session start/stop, speaker codec,
// writing audio back to the camera) and the test seams. Split out of recorder.go.

const defaultControlLease = 8 * time.Second

// ensureControlClient returns the active recording MISS client if present,
// otherwise acquires a short-lived control-only P2P session. Cameras typically
// accept only one P2P session, so this session is released promptly after
// PTZ/control commands.
func (r *XiaomiRecorder) ensureControlClient() (*MISSClient, error) {
	r.missMu.Lock()
	client := r.missClient
	r.missMu.Unlock()
	if client != nil {
		return client, nil
	}

	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if r.controlClient != nil && time.Now().Before(r.controlExpiry) {
		return r.controlClient, nil
	}
	if r.controlClient != nil {
		old := r.controlClient
		r.controlClient = nil
		if r.controlRelease != nil {
			r.controlRelease.Stop()
			r.controlRelease = nil
		}
		_ = old.StopMedia()
		_ = old.Conn.Close()
	}

	if r.cfg.ControlDial != nil {
		c, err := r.cfg.ControlDial()
		if err != nil {
			return nil, err
		}
		r.storeControlClient(c)
		return c, nil
	}
	if r.cfg.DID == "" || r.cfg.CloudCfg.UserID == "" || r.cfg.CloudCfg.Token == "" {
		return nil, ErrNotConnected
	}
	missURL, _, err := ResolveMISSURL(r.cfg.CloudCfg, r.cfg.DID, r.cfg.Model)
	if err != nil {
		return nil, fmt.Errorf("xiaomi control dial: %w", err)
	}
	c, err := NewMISSClient(missURL, r.cfg.IdleTimeout)
	if err != nil {
		return nil, fmt.Errorf("xiaomi control connect: %w", err)
	}
	if err := c.StartMedia(r.cfg.Channel, r.cfg.Quality, false); err != nil {
		_ = c.Conn.Close()
		return nil, fmt.Errorf("xiaomi control start media: %w", err)
	}
	r.storeControlClient(c)
	return c, nil
}

func (r *XiaomiRecorder) storeControlClient(c *MISSClient) {
	lease := r.controlLease
	if lease <= 0 {
		lease = defaultControlLease
	}
	r.controlClient = c
	r.controlExpiry = time.Now().Add(lease)
	if r.controlRelease != nil {
		r.controlRelease.Stop()
	}
	r.controlRelease = time.AfterFunc(lease, r.closeControlClient)
}

// closeControlClient releases the control-only session once its lease expires.
func (r *XiaomiRecorder) closeControlClient() {
	r.controlMu.Lock()
	c := r.controlClient
	r.controlClient = nil
	r.controlExpiry = time.Time{}
	r.controlRelease = nil
	r.controlMu.Unlock()
	if c != nil {
		_ = c.StopMedia()
		_ = c.Conn.Close()
	}
}

// ExtendControlLease keeps the control-only P2P session alive for a
// press-and-hold PTZ gesture (bounded to avoid holding the single slot forever).
func (r *XiaomiRecorder) ExtendControlLease(extra time.Duration) {
	if extra <= 0 || extra > 10*time.Second {
		extra = 10 * time.Second
	}
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if r.controlClient == nil {
		return
	}
	newExpiry := time.Now().Add(extra)
	if newExpiry.After(r.controlExpiry) {
		r.controlExpiry = newExpiry
		if r.controlRelease != nil {
			r.controlRelease.Reset(time.Until(newExpiry))
		}
	}
}

// MotorControl sends a PTZ motor control command to the Xiaomi camera.
// direction: "left", "right", "up", "down"; speed: 1-100.
func (r *XiaomiRecorder) MotorControl(direction string, speed int) error {
	client, err := r.ensureControlClient()
	if err != nil {
		return err
	}
	return client.MotorControl(direction, speed)
}

// GetPosition queries the camera PTZ position over the active MISS session.
func (r *XiaomiRecorder) GetPosition() (XiaomiPTZPosition, error) {
	client, err := r.ensureControlClient()
	if err != nil {
		return XiaomiPTZPosition{}, err
	}
	return client.GetPosition()
}

// Command sends an encrypted MISS command over the active session (used by
// optical zoom and other model-specific controls).
func (r *XiaomiRecorder) Command(cmd uint32, payload []byte) error {
	client, err := r.ensureControlClient()
	if err != nil {
		return err
	}
	return client.Command(cmd, payload)
}

// SDFiles lists SD card recordings via CS2 channel 1 RDT.
func (r *XiaomiRecorder) SDFiles(timeout time.Duration) ([]SDFile, error) {
	client, err := r.ensureControlClient()
	if err != nil {
		return nil, err
	}
	return client.SDFiles(timeout)
}

// SDEvents lists event types of SD card recordings via CS2 channel 1 RDT.
func (r *XiaomiRecorder) SDEvents(day string, timeout time.Duration) ([]SDEvent, error) {
	client, err := r.ensureControlClient()
	if err != nil {
		return nil, err
	}
	return client.SDEvents(day, timeout)
}

// StartPlayback switches the active MISS session to SD card playback at the
// exact unix start of a recorded file (speed 1/2/4/8/16).
func (r *XiaomiRecorder) StartPlayback(at int64, speed int, channel string, timeout time.Duration) (PlaybackResponse, error) {
	client, err := r.ensureControlClient()
	if err != nil {
		return PlaybackResponse{}, err
	}
	return client.StartPlayback(at, speed, channel, timeout)
}

// ReturnToLive switches an active MISS session back from SD playback to live.
func (r *XiaomiRecorder) ReturnToLive() error {
	client, err := r.ensureControlClient()
	if err != nil {
		return err
	}
	quality, ch := r.cfg.Quality, r.cfg.Channel
	return client.StartMedia(ch, quality, r.cfg.AudioEnabled)
}

// GetDeviceInfo fetches device information from the Xiaomi camera.
// Returns a map with keys like "firmware_version", "hardware_version", etc.
func (r *XiaomiRecorder) GetDeviceInfo() (map[string]interface{}, error) {
	client, err := r.ensureControlClient()
	if err != nil {
		return nil, err
	}
	return client.GetDeviceInfo()
}

// StartTwoWayAudio starts two-way audio on the Xiaomi camera.
// Returns an error if the recorder is not connected.
func (r *XiaomiRecorder) StartTwoWayAudio() error {
	r.missMu.Lock()
	client := r.missClient
	r.missMu.Unlock()
	if client == nil {
		return ErrNotConnected
	}
	return client.StartSpeaker()
}

// StopTwoWayAudio stops two-way audio playback.
func (r *XiaomiRecorder) StopTwoWayAudio() error {
	r.missMu.Lock()
	client := r.missClient
	r.missMu.Unlock()
	if client == nil {
		return ErrNotConnected
	}
	return client.wirePacket(missCmdSpeakerStop, nil)
}

// SpeakerCodec returns the audio codec ID for two-way audio speaker output.
// Returns 0 if the camera model does not support two-way audio.
func (r *XiaomiRecorder) SpeakerCodec() uint32 {
	r.missMu.Lock()
	client := r.missClient
	r.missMu.Unlock()
	if client == nil {
		return 0
	}
	return client.SpeakerCodec()
}

// WriteAudioToCamera sends an audio payload to the Xiaomi camera
// for two-way audio playback.
// codecID is the MISS codec ID for the audio format (e.g. missCodecPCMU).
func (r *XiaomiRecorder) WriteAudioToCamera(codecID uint32, payload []byte) error {
	r.missMu.Lock()
	client := r.missClient
	r.missMu.Unlock()
	if client == nil {
		return ErrNotConnected
	}
	return client.WriteAudio(codecID, payload)
}

// SetMISSClientForTest sets the MISS client for testing purposes only.
func (r *XiaomiRecorder) SetMISSClientForTest(c *MISSClient) {
	r.missMu.Lock()
	defer r.missMu.Unlock()
	r.missClient = c
}

// NewTestMISSClient creates a MISSClient for testing with a dummy 32-byte key.
func NewTestMISSClient(conn MISSConn) *MISSClient {
	c := &MISSClient{Conn: conn, key: make([]byte, 32)}
	c.startRDTLoop()
	return c
}
