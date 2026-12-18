package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/transcoding"
	"github.com/stretchr/testify/require"
)

// POST /api/cameras persists transcoding and dark-frame fields exactly like
// PUT does; the edit form sends them on create.
func TestHandleCreateCamera_PersistsTranscodingAndDarkFrame(t *testing.T) {
	h := setupDedupHandler(t)
	body := `{"name":"Cam","protocol":"rtsp","encoding":"h264","url":"rtsp://192.0.2.9:554/s",
		"transcoding":{"enabled":true,"target_codec":"h264","preset":"faster","bitrate":"4M","crf":20},
		"dark_frame_filter_enabled":true,"dark_frame_threshold":18}`
	rr := doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())

	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &created))
	cam := h.camMgr.GetCameraConfig(created.ID)
	require.NotNil(t, cam)
	require.Equal(t, &config.CameraTranscodingConfig{
		Enabled: true, TargetCodec: "h264", Preset: "faster", Bitrate: "4M", CRF: 20,
	}, cam.Transcoding)
	require.True(t, cam.DarkFrameFilterEnabled)
	require.Equal(t, 18, cam.DarkFrameThreshold)

	// The 201 body carries the same fields back (injectYAMLConfigFields).
	var resp struct {
		Transcoding    *config.CameraTranscodingConfig `json:"transcoding"`
		DarkFrameOn    bool                            `json:"dark_frame_filter_enabled"`
		DarkFrameThold int                             `json:"dark_frame_threshold"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	require.Equal(t, true, resp.Transcoding != nil && resp.Transcoding.Enabled)
	require.True(t, resp.DarkFrameOn)
	require.Equal(t, 18, resp.DarkFrameThold)
}

// Manual task creation is an explicit user action and is NOT gated on the
// camera's auto-transcode switch (#1399 UX decision): the per-camera flag
// governs which NEW recordings auto-transcode; a resource preference must not
// veto a one-off playback request. The global switch still gates via the
// manager check (503).
func TestTranscodeManualCreate_IgnoresPerCameraAutoSwitch(t *testing.T) {
	db, store := setupTestDB(t)
	h := TestHandler(db, store)

	seedRecording(t, db, &model.Recording{
		ID:        "rec-001",
		CameraID:  "cam-001",
		FilePath:  "/data/cam-001/segment.mp4",
		Format:    model.Format("h265"),
		StartedAt: time.Now().Add(-5 * time.Minute),
		EndedAt:   time.Now(),
		Duration:  300,
		FileSize:  1024000,
	})
	h.transcodeMgr = &mockTranscodeManager{
		status: transcoding.ManagerStatus{Enabled: true},
		queue:  &mockTranscodeQueue{db: db},
	}
	h.config = &config.Config{
		Transcoding: config.TranscodingConfig{Enabled: true},
		Cameras: []config.CameraConfig{{
			ID: "cam-001",
			// Auto-transcode explicitly OFF for this camera — manual requests
			// must still go through.
			Transcoding: &config.CameraTranscodingConfig{Enabled: false, TargetCodec: "h264"},
		}},
	}

	rr := doTranscodeBodyRequest(t, h, http.MethodPost, "/api/transcoding/tasks",
		map[string]any{"camera_id": "cam-001", "recording_id": "rec-001", "target_codec": "h264"})
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
}

// The bulk backfill endpoint KEEPS the per-camera gate: retroactively
// transcoding every recording IS the auto-transcode policy applied to
// history, and its 400 still names the setting (#1399 follow-up).
func TestTranscodeBackfill_StillGatedByPerCameraSwitch(t *testing.T) {
	db, store := setupTestDB(t)
	h := TestHandler(db, store)
	h.config = &config.Config{
		Transcoding: config.TranscodingConfig{Enabled: true},
		Cameras: []config.CameraConfig{{
			ID:          "cam-001",
			Transcoding: &config.CameraTranscodingConfig{Enabled: false},
		}},
	}

	rr := doTranscodeRequest(t, h, http.MethodPost, "/api/transcoding/backfill?camera_id=cam-001")
	require.Equal(t, http.StatusBadRequest, rr.Code, "body: %s", rr.Body.String())
	require.Contains(t, rr.Body.String(), "is not enabled for camera")
	require.Contains(t, rr.Body.String(), "Settings")
}
