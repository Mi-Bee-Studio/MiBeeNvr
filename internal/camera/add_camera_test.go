package camera

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/event"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/stretchr/testify/require"
)

// pending skips the recorder start: these tests exercise the config/DB
// bookkeeping of an add, not the recorder's network bring-up.
const pending = "pending_activation"

func dupOf(t *testing.T, err error, existingID string) {
	t.Helper()
	var exists *model.CameraAlreadyExistsError
	require.ErrorAs(t, err, &exists)
	require.Equal(t, existingID, exists.ExistingCameraID, "the refusal must name the enrolled camera")
	require.Contains(t, err.Error(), existingID)
}

// TestAddCamera_DuplicateStream: a re-submitted add mints a fresh ID, so ID
// dedup cannot tell it from the enrolled camera — its stream can. The second
// entry is refused and names the first; another channel of the same device
// stays addable.
func TestAddCamera_DuplicateStream(t *testing.T) {
	cfg := testConfig()
	cfg.Cameras = nil
	mgr, _, db, _ := newTestManagerWithCfg(t, cfg)
	ctx := context.Background()

	add := func(cam config.CameraConfig) error {
		cam.ActivationState = pending
		_, err := mgr.AddCamera(ctx, cam)
		return err
	}
	stream := func(id, protocol, url string) config.CameraConfig {
		return config.CameraConfig{ID: id, Name: id, Protocol: protocol, URL: url}
	}

	require.NoError(t, add(stream("cam-front", "rtsp", "rtsp://admin:pw@192.0.2.5:554/front")))
	dupOf(t, add(stream("cam-front-again", "rtsp", "rtsp://192.0.2.5/front")), "cam-front")
	// Another channel of the same device is another camera: an NVR exposes
	// one RTSP path per channel on a single host.
	require.NoError(t, add(stream("cam-front-sub", "rtsp", "rtsp://192.0.2.5/front/sub")))

	require.NoError(t, add(stream("cam-snap", "http", "http://192.0.2.6:80/frame.jpg")))
	dupOf(t, add(stream("cam-snap-again", "http", "http://192.0.2.6/frame.jpg")), "cam-snap")

	require.NoError(t, add(stream("cam-mi", "xiaomi", "xiaomi://655448418")))
	miAgain := stream("cam-mi-again", "xiaomi", "")
	miAgain.DID = "655448418" // the add form sends the DID in the URL
	dupOf(t, add(miAgain), "cam-mi")
	miLens2 := stream("cam-mi-lens2", "xiaomi", "xiaomi://655448418")
	miLens2.Channel = "1"
	require.NoError(t, add(miLens2), "the second lens is its own camera")

	const gbDev, gbCh1, gbCh2 = "34020000001310000001", "34020000001320000001", "34020000001320000002"
	gb := func(id, channelID string) config.CameraConfig {
		cam := stream(id, "gb28181", "")
		cam.GB28181 = config.GB28181ChannelConfig{DeviceID: gbDev, ChannelID: channelID}
		return cam
	}
	require.NoError(t, add(gb("gb-"+gbCh1, gbCh1)))
	// The user adds the same channel by hand (an API add mints a cam- ID).
	dupOf(t, add(gb("cam-manual", gbCh1)), "gb-"+gbCh1)
	require.NoError(t, add(gb("gb-"+gbCh2, gbCh2)))

	push := func(id, key string) config.CameraConfig {
		cam := stream(id, "rtmp", "")
		cam.StreamKey = key
		return cam
	}
	require.NoError(t, add(push("cam-push", "porch")))
	dupOf(t, add(push("cam-push-again", "porch")), "cam-push")

	// One entry per stream made it through.
	rows, err := db.ListCameras(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 8)
}

// TestAddCamera_DuplicateStreamConcurrent: two adds of the same stream racing
// each other (a double click, a retried request). The check-then-append runs
// under configMu, so exactly one wins.
func TestAddCamera_DuplicateStreamConcurrent(t *testing.T) {
	cfg := testConfig()
	cfg.Cameras = nil
	mgr, _, _, _ := newTestManagerWithCfg(t, cfg)

	const adds = 8
	errs := make(chan error, adds)
	var start sync.WaitGroup
	start.Add(1)
	for range adds {
		go func() {
			start.Wait()
			_, err := mgr.AddCamera(context.Background(), config.CameraConfig{
				Name: "Front", Protocol: "rtsp", Encoding: "h264",
				URL: "rtsp://192.0.2.5/front", ActivationState: pending,
			})
			errs <- err
		}()
	}
	start.Done()

	won := 0
	for range adds {
		err := <-errs
		if err == nil {
			won++
			continue
		}
		var exists *model.CameraAlreadyExistsError
		require.ErrorAs(t, err, &exists)
	}
	require.Equal(t, 1, won)
	require.Len(t, mgr.cfg.Cameras, 1)
}

// TestAddCamera_ArchivedStreamCanBeReAdded: identity dedup reads the live
// config, so archiving a camera frees its stream for a deliberate re-add —
// the archived row keeps its recordings.
func TestAddCamera_ArchivedStreamCanBeReAdded(t *testing.T) {
	cfg := testConfig()
	cfg.Cameras = nil
	mgr, _, db, _ := newTestManagerWithCfg(t, cfg)
	ctx := context.Background()
	stream := config.CameraConfig{
		ID: "cam-old", Name: "Old", Protocol: "http", Encoding: "jpeg",
		URL: "http://192.0.2.5/frame.jpg", ActivationState: pending,
	}
	_, err := mgr.AddCamera(ctx, stream)
	require.NoError(t, err)
	require.NoError(t, mgr.ArchiveCamera(ctx, "cam-old"))

	stream.ID, stream.Name = "cam-new", "New"
	id, err := mgr.AddCamera(ctx, stream)
	require.NoError(t, err, "an archived camera does not hold its stream")
	require.Equal(t, "cam-new", id)

	row, err := db.GetCamera(ctx, "cam-old")
	require.NoError(t, err)
	require.NotNil(t, row)
	require.True(t, row.Archived)
}

// TestAddCamera_PersistFailureLeavesNoDBRow: the camera list is served from
// the DB while the dedup reads the config. A row written before the config
// was durable outlived a failed persist as a DB-only camera — invisible to
// the dedup, it sat in the list next to the user's next attempt as a
// duplicate.
func TestAddCamera_PersistFailureLeavesNoDBRow(t *testing.T) {
	cfg := testConfig()
	cfg.Cameras = nil
	mgr, _, db, _ := newTestManagerWithCfg(t, cfg)
	// A config path whose directory does not exist: the atomic write cannot
	// create its temp file.
	mgr.configPath = filepath.Join(t.TempDir(), "missing", "config.yaml")

	_, err := mgr.AddCamera(context.Background(), config.CameraConfig{
		ID: "cam-doomed", Name: "Doomed", Protocol: "http", Encoding: "jpeg",
		URL: "http://192.0.2.5/frame.jpg", ActivationState: pending,
	})
	require.Error(t, err)

	require.Nil(t, mgr.GetCameraConfig("cam-doomed"), "rolled back from the live config")
	require.Empty(t, mgr.loadSnapshot().configs)
	rows, err := db.ListCameras(context.Background())
	require.NoError(t, err)
	require.Empty(t, rows, "a camera that never made it to disk must not sit in the DB")

	// The stream is free again: once the config is writable, the add goes through.
	mgr.configPath = filepath.Join(t.TempDir(), "config.yaml")
	_, err = mgr.AddCamera(context.Background(), config.CameraConfig{
		ID: "cam-retry", Name: "Retry", Protocol: "http", Encoding: "jpeg",
		URL: "http://192.0.2.5/frame.jpg", ActivationState: pending,
	})
	require.NoError(t, err)
}

// TestAddCamera_DBFailureKeepsDurableConfig: the other side of the order — a
// DB write that fails after the config is on disk leaves a camera the next
// boot re-upserts (Start), never one that exists only in the DB.
func TestAddCamera_DBFailureKeepsDurableConfig(t *testing.T) {
	cfg := testConfig()
	cfg.Cameras = nil
	mgr, _, db, configPath := newTestManagerWithCfg(t, cfg)
	require.NoError(t, db.Close())

	id, err := mgr.AddCamera(context.Background(), config.CameraConfig{
		ID: "cam-nodb", Name: "NoDB", Protocol: "http", Encoding: "jpeg",
		URL: "http://192.0.2.5/frame.jpg", ActivationState: pending,
	})
	require.NoError(t, err, "a failed DB write is logged, not fatal")
	require.Equal(t, "cam-nodb", id)

	loaded, err := config.Load(configPath)
	require.NoError(t, err)
	found := false
	for _, cam := range loaded.Cameras {
		if cam.ID == "cam-nodb" {
			found = true
		}
	}
	require.True(t, found, "the camera must be durable in the config")
}

// TestEnrollCameraLeavesAnnouncementToCaller: engine enrollment must not
// announce. The engine publishes camera.added itself once the records that
// follow the add are stored; a second event from the manager made every
// auto-discovered camera toast and notify twice.
func TestEnrollCameraLeavesAnnouncementToCaller(t *testing.T) {
	cfg := testConfig()
	cfg.Cameras = nil
	mgr, bus := newManagerWithBus(t, cfg)
	events := make(chan event.Event, 4)
	require.NoError(t, bus.SubscribeByPrefix(event.TopicCameraAdded, events, 4))

	id, err := mgr.EnrollCamera(context.Background(), config.CameraConfig{
		ID: "cam-auto", Name: "Auto", Protocol: "http", Encoding: "jpeg",
		URL: "http://192.0.2.5/frame.jpg", ActivationState: pending,
	})
	require.NoError(t, err)
	require.Equal(t, "cam-auto", id)
	require.NotNil(t, mgr.GetCameraConfig("cam-auto"), "the camera itself is added")

	select {
	case evt := <-events:
		t.Fatalf("EnrollCamera must not announce; got %s", evt.Topic)
	default:
	}
}

// --- GB28181 enroll vs retire ---

const (
	gbEnrollDeviceID  = "34020000001310000001"
	gbEnrollChannelID = "34020000001320000001"
)

func TestGBEnrollGate(t *testing.T) {
	var g gbEnrollGate
	key := gbEnrollKey(gbEnrollDeviceID, gbEnrollChannelID)

	// No enroll in flight: a retire has nothing to defer to.
	require.False(t, g.retire(key))
	require.False(t, g.pending(key))
	require.False(t, g.end(key), "end without begin is a no-op")
	require.Empty(t, g.states)

	// A retire that lands mid-enroll is deferred: the enroll yields.
	g.begin(key)
	require.True(t, g.retire(key))
	require.True(t, g.pending(key))
	require.True(t, g.end(key))
	require.Empty(t, g.states)

	// An enroll that runs untouched.
	g.begin(key)
	require.False(t, g.pending(key))
	require.False(t, g.end(key))
	require.Empty(t, g.states)

	// Two concurrent enrolls: the request outlives the first to finish.
	g.begin(key)
	g.begin(key)
	require.True(t, g.retire(key))
	require.True(t, g.end(key))
	require.True(t, g.pending(key), "the second enroll must still see the retire")
	require.True(t, g.end(key))
	require.Empty(t, g.states)
}

// TestEnsureGB28181Camera_RetireDuringProbeWins: the catalog supersedes a
// channel while its enroll sits in the ONVIF serial probe. The retire has no
// camera to archive yet; without the gate the late enroll created one anyway
// — a camera for a channel the platform had already dropped, next to the real
// channel's camera.
func TestEnsureGB28181Camera_RetireDuringProbeWins(t *testing.T) {
	probeStarted, release := make(chan struct{}), make(chan struct{})
	oldProbe := probeGBSerial
	probeGBSerial = func(context.Context, string) (string, bool) {
		close(probeStarted)
		<-release
		return "", false
	}
	t.Cleanup(func() {
		probeGBSerial = oldProbe
		clear(gbSerialCache)
	})

	cfg := testConfig()
	cfg.Cameras = nil
	mgr, _, db, _ := newTestManagerWithCfg(t, cfg)

	done := make(chan error, 1)
	go func() {
		done <- mgr.EnsureGB28181Camera(gbEnrollDeviceID, gbEnrollChannelID, "", "192.0.2.9")
	}()
	<-probeStarted

	require.NoError(t, mgr.ArchiveGB28181Camera(gbEnrollDeviceID, gbEnrollChannelID))
	close(release)
	require.NoError(t, <-done)

	_, ok := mgr.GB28181CameraIDByChannel(gbEnrollDeviceID, gbEnrollChannelID)
	require.False(t, ok, "the retired channel must not leave a camera behind")
	require.Empty(t, mgr.loadSnapshot().configs)
	rows, err := db.ListCameras(context.Background())
	require.NoError(t, err)
	require.Empty(t, rows)
}

// TestEnsureGB28181Camera_RetireMidAddArchivesCamera: the retire lands after
// the enroll's check, while it is adding the camera. The camera exists by the
// time the enroll finishes, so the enroll archives it — retired for good, and
// announced only once as an engine's add.
func TestEnsureGB28181Camera_RetireMidAddArchivesCamera(t *testing.T) {
	restore := stubProbe("", false)
	defer restore()

	addStarted, release := make(chan struct{}), make(chan struct{})
	var hold sync.Once
	oldAdd := gbEnrollAdd
	gbEnrollAdd = func(cm *CameraManager, ctx context.Context, cam config.CameraConfig, announce string) (string, error) {
		hold.Do(func() {
			close(addStarted)
			<-release
		})
		return cm.addCamera(ctx, cam, announce)
	}
	t.Cleanup(func() { gbEnrollAdd = oldAdd })

	cfg := testConfig()
	cfg.Cameras = nil
	mgr, bus := newManagerWithBus(t, cfg)
	events := make(chan event.Event, 4)
	require.NoError(t, bus.SubscribeByPrefix(event.TopicCameraAdded, events, 4))

	done := make(chan error, 1)
	go func() {
		done <- mgr.EnsureGB28181Camera(gbEnrollDeviceID, gbEnrollChannelID, "", "192.0.2.9")
	}()
	<-addStarted

	require.NoError(t, mgr.ArchiveGB28181Camera(gbEnrollDeviceID, gbEnrollChannelID))
	close(release)
	require.NoError(t, <-done)

	cameraID := "gb-" + gbEnrollChannelID
	_, ok := mgr.GB28181CameraIDByChannel(gbEnrollDeviceID, gbEnrollChannelID)
	require.False(t, ok, "the retire must win")
	require.Nil(t, mgr.GetCameraConfig(cameraID))
	// Archived, not merely never created.
	row, err := mgr.db.GetCamera(context.Background(), cameraID)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.True(t, row.Archived)

	// Announced once, as an engine's add.
	select {
	case evt := <-events:
		data, ok := evt.Data.(map[string]any)
		require.True(t, ok)
		require.Equal(t, cameraID, data["camera_id"])
		require.Equal(t, "auto", data["source"])
	default:
		t.Fatal("the enroll must announce the camera it created")
	}
	select {
	case evt := <-events:
		t.Fatalf("one camera, one camera.added; got a second: %+v", evt.Data)
	default:
	}

	// The gate holds nothing back: a later enroll goes through and is retired
	// on the spot.
	require.NoError(t, mgr.EnsureGB28181Camera(gbEnrollDeviceID, gbEnrollChannelID, "", "192.0.2.9"))
	_, ok = mgr.GB28181CameraIDByChannel(gbEnrollDeviceID, gbEnrollChannelID)
	require.True(t, ok)
	require.NoError(t, mgr.ArchiveGB28181Camera(gbEnrollDeviceID, gbEnrollChannelID))
	_, ok = mgr.GB28181CameraIDByChannel(gbEnrollDeviceID, gbEnrollChannelID)
	require.False(t, ok)
}

// TestEnsureGB28181Camera_AnnouncedAsAuto: GB28181 auto-enroll is an engine's
// add — the event says so, so the UI messages it as automatic.
func TestEnsureGB28181Camera_AnnouncedAsAuto(t *testing.T) {
	cfg := testConfig()
	cfg.Cameras = nil
	cfg.GB28181.AllowSameIPEnroll = true // skip cross-protocol probes
	mgr, bus := newManagerWithBus(t, cfg)
	events := make(chan event.Event, 4)
	require.NoError(t, bus.SubscribeByPrefix(event.TopicCameraAdded, events, 4))

	require.NoError(t, mgr.EnsureGB28181Camera(gbEnrollDeviceID, gbEnrollChannelID, "Front", ""))

	select {
	case evt := <-events:
		data, ok := evt.Data.(map[string]any)
		require.True(t, ok)
		require.Equal(t, "gb-"+gbEnrollChannelID, data["camera_id"])
		require.Equal(t, "auto", data["source"])
	case <-time.After(5 * time.Second):
		t.Fatal("camera.added event never published")
	}
	select {
	case evt := <-events:
		t.Fatalf("one camera, one camera.added; got a second: %+v", evt.Data)
	default:
	}
}

// TestEnsureGB28181Camera_AlreadyEnrolledIsIdempotent: a channel that is
// enrolled returns at once, closing the enroll it opened for that check.
func TestEnsureGB28181Camera_AlreadyEnrolledIsIdempotent(t *testing.T) {
	restore := stubProbe("", false)
	defer restore()

	cfg := testConfig()
	cfg.Cameras = []config.CameraConfig{{
		ID: "gb-" + gbEnrollChannelID, Name: "Front", Protocol: "gb28181",
		GB28181: config.GB28181ChannelConfig{DeviceID: gbEnrollDeviceID, ChannelID: gbEnrollChannelID},
	}}
	mgr, _, _, _ := newTestManagerWithCfg(t, cfg)

	require.NoError(t, mgr.EnsureGB28181Camera(gbEnrollDeviceID, gbEnrollChannelID, "", "192.0.2.9"))
	_, ok := mgr.GB28181CameraIDByChannel(gbEnrollDeviceID, gbEnrollChannelID)
	require.True(t, ok, "an enrolled channel keeps its camera")
	require.Empty(t, mgr.gbEnroll.states, "the idempotent return must not leave an enroll open")
}

// TestEnsureGB28181Camera_RetireReachingIdempotentEnrollArchives: the retire
// lands once the enroll has begun but before its own lookup has seen the
// channel's camera. The retire left the channel to the enroll, so the enroll
// must archive the camera it finds — not return "already enrolled" and leave
// the retired channel its camera.
func TestEnsureGB28181Camera_RetireReachingIdempotentEnrollArchives(t *testing.T) {
	cameraID := "gb-" + gbEnrollChannelID
	cfg := testConfig()
	cfg.Cameras = nil
	mgr, _, db, _ := newTestManagerWithCfg(t, cfg)
	require.NoError(t, mgr.EnsureGB28181Camera(gbEnrollDeviceID, gbEnrollChannelID, "Front", ""))

	// The interleaving the gate exists for, entered from the retire's side:
	// an enroll is in flight and the retire defers to it.
	key := gbEnrollKey(gbEnrollDeviceID, gbEnrollChannelID)
	mgr.gbEnroll.begin(key)
	require.True(t, mgr.gbEnroll.retire(key))

	require.NoError(t, mgr.EnsureGB28181Camera(gbEnrollDeviceID, gbEnrollChannelID, "Front", ""))

	_, ok := mgr.GB28181CameraIDByChannel(gbEnrollDeviceID, gbEnrollChannelID)
	require.False(t, ok, "the retire must take the camera the enroll found")
	row, err := db.GetCamera(context.Background(), cameraID)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.True(t, row.Archived)
	require.True(t, mgr.gbEnroll.end(key), "closing the enroll the test opened")
	require.Empty(t, mgr.gbEnroll.states)
}
