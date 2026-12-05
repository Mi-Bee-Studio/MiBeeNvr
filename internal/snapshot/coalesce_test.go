package snapshot

// Capture coalescing tests (#73): concurrent captures for one camera share a
// single in-flight attempt, and a fresh result serves later callers for the
// cache TTL — N parallel requests must cost one decode, not N serial decodes
// (a 1080p HEVC decode is ~1.5s on ARM).

import (
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/streamhub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slowHubRecorder answers captures through a hub whose decode blocks briefly,
// counting how many times the decode actually ran.
func coalesceFixture(t *testing.T, decodeMS int, calls *atomic.Int64) *Capturer {
	t.Helper()
	hub := streamhub.New()
	hub.Broadcast(1000, h264IDRAU(), true)
	return &Capturer{
		Decode: func([][]byte) ([]byte, error) {
			if calls.Add(1) == 1 {
				time.Sleep(time.Duration(decodeMS) * time.Millisecond) // hold the first caller in-flight
			}
			return []byte("decoded-jpeg"), nil
		},
		Recorder: stubCamSource{rec: &hubRecorder{hub: hub}},
		Config:   stubConfigSource{cam: &config.CameraConfig{}},
		Client:   http.DefaultClient,
	}
}

func TestCapturer_ConcurrentCapturesShareOneDecode(t *testing.T) {
	var calls atomic.Int64
	c := coalesceFixture(t, 120, &calls)

	const n = 6
	var wg sync.WaitGroup
	results := make([][]byte, n)
	errs := make([]error, n)
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = c.Capture("cam")
		}(i)
	}
	close(start)
	wg.Wait()

	for i := range n {
		require.NoError(t, errs[i])
		assert.Equal(t, []byte("decoded-jpeg"), results[i])
	}
	assert.EqualValues(t, 1, calls.Load(), "concurrent captures must share one in-flight decode")
}

func TestCapturer_CacheServesRepeatCallers(t *testing.T) {
	var calls atomic.Int64
	c := coalesceFixture(t, 0, &calls)

	got, err := c.Capture("cam")
	require.NoError(t, err)
	assert.Equal(t, []byte("decoded-jpeg"), got)
	got, err = c.Capture("cam") // within the TTL: served from cache
	require.NoError(t, err)
	assert.Equal(t, []byte("decoded-jpeg"), got)
	assert.EqualValues(t, 1, calls.Load(), "repeat capture within the TTL must not decode again")
}

func TestCapturer_CacheExpiresAfterTTL(t *testing.T) {
	oldTTL := captureCacheTTL
	captureCacheTTL = 5 * time.Millisecond
	t.Cleanup(func() { captureCacheTTL = oldTTL })

	var calls atomic.Int64
	c := coalesceFixture(t, 0, &calls)
	_, err := c.Capture("cam")
	require.NoError(t, err)
	time.Sleep(15 * time.Millisecond) // past the shortened TTL
	_, err = c.Capture("cam")
	require.NoError(t, err)
	assert.EqualValues(t, 2, calls.Load(), "capture past the TTL must decode again")
}

func TestCapturer_ErrorCachedForTTL(t *testing.T) {
	var calls atomic.Int64
	srvURL := "http://127.0.0.1:1/nope" // refuses instantly
	hub := streamhub.New()
	hub.Broadcast(1000, h264IDRAU(), true)
	c := &Capturer{
		Decode: func([][]byte) ([]byte, error) {
			calls.Add(1)
			return nil, errors.New("decode failed")
		},
		Recorder: stubCamSource{rec: &hubRecorder{hub: hub}},
		Config:   stubConfigSource{cam: &config.CameraConfig{SnapshotURL: srvURL}},
		Client:   http.DefaultClient,
	}

	_, err1 := c.Capture("cam")
	require.Error(t, err1)
	_, err2 := c.Capture("cam") // within the TTL: shared failure
	require.Error(t, err2)
	assert.EqualValues(t, 1, calls.Load(), "the failing ladder must run once per TTL, not per caller")
}
