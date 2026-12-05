// Package snapshot captures still frames from any recorder type (#657/#656).
//
// Capture order (mirrors the issues' capability ladder):
//  1. JPEG-family recorders implementing LatestFrame() — direct, no network
//  2. H.264/H.265 cameras: one-shot StreamHub subscribe (the IDR cache replays
//     the cached param-sets+IDR access unit immediately — no GOP wait)
//     decoded to JPEG in pure Go (internal/codec via DecodeFunc), with the
//     OPTIONAL FFmpeg subprocess as per-frame fallback for streams the
//     pure-Go decoders reject
//  3. cameras with a configured snapshot URL (ONVIF GetSnapshotUri): direct
//     HTTP fetch with the camera's credentials
//
// FFmpeg stays optional: when absent, the pure-Go path still serves most
// streams; anything it rejects fails and the caller degrades (API keeps 404,
// MQTT logs unsupported).

package snapshot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/streamhub"
)

// DecodeFunc decodes one Annex-B access unit (parameter sets + IDR) into a
// JPEG. Production wires transcoding.DecodeAUToJPEG; tests inject a stub.
type DecodeFunc func(au [][]byte) ([]byte, error)

// ErrNoFrame is returned when no capture path can produce a frame for the
// camera (wrong recorder type, no hub frames yet, FFmpeg absent and no
// snapshot URL). Callers degrade gracefully on it.
var ErrNoFrame = errors.New("snapshot: no frame available for this camera")

const (
	// snapshotURLTimeout bounds the snapshot-URL fetch; snapshotBodyCap bounds
	// its body (a JPEG is a few MB at most).
	snapshotURLTimeout = 5 * time.Second
	snapshotBodyCap    = 8 << 20
)

// hubWaitTimeout bounds the one-shot StreamHub subscription: with the IDR
// cache the callback is immediate; without frames flowing (camera offline)
// this is pure wait. Var (not const) so tests can shorten it.
var hubWaitTimeout = 3 * time.Second

var subSeq atomic.Int64

// FrameFromRecorder captures one JPEG frame from the recorder:
// LatestFrame() fast path for JPEG-family recorders, otherwise a one-shot
// StreamHub subscription decoded through the injected DecodeFunc.
// Unwraps ONVIF delegate layers first.
func FrameFromRecorder(rec model.Recorder, decode DecodeFunc) ([]byte, error) {
	for {
		type delegater interface{ Delegate() model.Recorder }
		if u, ok := rec.(delegater); ok {
			if d := u.Delegate(); d != nil {
				rec = d
				continue
			}
		}
		break
	}

	type latestFramer interface{ LatestFrame() []byte }
	if lr, ok := rec.(latestFramer); ok {
		if frame := lr.LatestFrame(); frame != nil {
			return frame, nil
		}
	}

	type hubber interface{ GetHub() *streamhub.StreamHub }
	if h, ok := rec.(hubber); ok && decode != nil && h.GetHub() != nil {
		return frameFromHub(h.GetHub(), decode)
	}
	return nil, ErrNoFrame
}

// frameFromHub subscribes once, waits for the cached-IDR replay (or the next
// keyframe), and decodes it. The subscription is ALWAYS removed before
// returning — a leaked subscriber would pin frames forever.
func frameFromHub(hub *streamhub.StreamHub, decode DecodeFunc) ([]byte, error) {
	id := fmt.Sprintf("snapshot-%d", subSeq.Add(1))
	auCh := make(chan [][]byte, 1)
	if err := hub.Subscribe(id, func(_ int64, au [][]byte) {
		select {
		case auCh <- au:
		default: // first AU wins; later frames are dropped
		}
	}); err != nil {
		return nil, fmt.Errorf("snapshot: hub subscribe: %w", err)
	}
	defer hub.Unsubscribe(id)

	select {
	case au := <-auCh:
		jpeg, err := decode(au)
		if err != nil {
			return nil, fmt.Errorf("snapshot: decode: %w", err)
		}
		return jpeg, nil
	case <-time.After(hubWaitTimeout):
		return nil, ErrNoFrame
	}
}

// CameraSource resolves the live recorder (satisfied by *camera.CameraManager).
type CameraSource interface {
	GetRecorder(cameraID string) model.Recorder
}

// ConfigSource resolves per-camera snapshot URL + credentials (satisfied by
// *camera.CameraManager).
type ConfigSource interface {
	GetCameraConfig(cameraID string) *config.CameraConfig
}

// HTTPClient is the snapshot-URL fetch seam (tests inject a stub).
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// Capturer tries every capture capability in order for one camera.
type Capturer struct {
	Decode   DecodeFunc
	Client   HTTPClient
	Recorder CameraSource
	Config   ConfigSource
	// Metrics grades the ladder outcome (#73): frame / device_url / none.
	// Optional — nil skips the counting.
	Metrics *metrics.Metrics

	// Capture coalescing (#73): concurrent captures for the same camera
	// share one in-flight attempt, and a fresh result serves further callers
	// for captureCacheTTL. N parallel latest-frame/dashboard/MQTT requests
	// must cost ONE decode — on ARM a 1080p HEVC decode is ~1.5s and N
	// uncoalesced requests mean N serial decodes that punch through client
	// timeouts. Errors cache too (same short TTL): a dead camera's herd
	// shares one failure instead of stampeding the ladder.
	shareMu sync.Mutex
	cache   map[string]cacheEntry
	flight  singleflight.Group
}

type cacheEntry struct {
	jpeg []byte
	err  error
	at   time.Time
}

// captureCacheTTL bounds result reuse. Var so tests can shorten it.
var captureCacheTTL = time.Second

// fetchSnapshotURL is the injectable HTTP fetch (production: real transport).
var fetchSnapshotURL = fetchViaClient

// Capture produces one JPEG for the camera: recorder frame → hub+decode →
// configured snapshot URL — coalesced per camera and served from the 1s
// cache when fresh (#73).
func (c *Capturer) Capture(cameraID string) ([]byte, error) {
	c.shareMu.Lock()
	if ent, ok := c.cache[cameraID]; ok && time.Since(ent.at) < captureCacheTTL {
		c.shareMu.Unlock()
		return ent.jpeg, ent.err
	}
	c.shareMu.Unlock()

	v, err, _ := c.flight.Do(cameraID, func() (interface{}, error) {
		jpeg, err := c.capture(cameraID)
		c.shareMu.Lock()
		if c.cache == nil {
			c.cache = make(map[string]cacheEntry)
		}
		c.cache[cameraID] = cacheEntry{jpeg: jpeg, err: err, at: time.Now()}
		c.shareMu.Unlock()
		return jpeg, err
	})
	jpeg, _ := v.([]byte)
	return jpeg, err
}

// capture runs the un-coalesced ladder once.
func (c *Capturer) capture(cameraID string) ([]byte, error) {
	if rec := c.Recorder.GetRecorder(cameraID); rec != nil {
		jpeg, err := FrameFromRecorder(rec, c.Decode)
		if err == nil {
			c.countCapture("frame")
			return jpeg, nil
		}
		if !errors.Is(err, ErrNoFrame) {
			// A real decode failure is worth surfacing, but the snapshot-URL
			// fallback may still save us.
			if jpeg, urlErr := c.trySnapshotURL(cameraID); urlErr == nil {
				c.countCapture("device_url")
				return jpeg, nil
			}
			c.countCapture("none")
			return nil, err
		}
	}
	jpeg, err := c.trySnapshotURL(cameraID)
	if err == nil {
		c.countCapture("device_url")
		return jpeg, nil
	}
	c.countCapture("none")
	return nil, err
}

func (c *Capturer) countCapture(path string) {
	if c.Metrics != nil {
		c.Metrics.RecordSnapshotCapture(path)
	}
}

func (c *Capturer) trySnapshotURL(cameraID string) ([]byte, error) {
	if c.Config == nil || c.Client == nil {
		return nil, ErrNoFrame
	}
	cam := c.Config.GetCameraConfig(cameraID)
	if cam == nil || strings.TrimSpace(cam.SnapshotURL) == "" {
		return nil, ErrNoFrame
	}
	return fetchSnapshotURL(c.Client, cam.SnapshotURL, cam.Username, cam.Password)
}

func fetchViaClient(client HTTPClient, url, username, password string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), snapshotURLTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// Cameras commonly require Basic auth on the snapshot endpoint even when
	// the ONVIF service itself is unauthenticated (mirrors handleSnapshot).
	if username != "" {
		req.SetBasicAuth(username, password)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("snapshot: snapshot URL returned %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, snapshotBodyCap+1))
	if err != nil {
		return nil, err
	}
	if len(body) > snapshotBodyCap {
		return nil, errors.New("snapshot: snapshot URL body exceeds cap")
	}
	return body, nil
}
